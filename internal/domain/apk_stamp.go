package domain

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"os"
)

const (
	// apkProvisionBlockID is our custom APK Signing Block v2/v3 ID-value pair ("MEDI").
	// Android's APK Signature Scheme v2/v3 verifier ignores unknown ID-value pairs inside
	// the APK Signing Block (and normalizes EOCD centralDirOffset to apkSigBlockOffset
	// before hashing), so embedding server_url + single-use link code preserves the
	// permanent release keystore signature 100% intact with zero re-signing.
	apkProvisionBlockID uint32 = 0x4d454449

	apkSigBlockMagic = "APK Sig Block 42"
	zipEOCDSignature = uint32(0x06054b50)
)

// APKProvisionPayload is embedded in the APK Signing Block for zero-touch first-launch linking.
type APKProvisionPayload struct {
	ServerURL   string `json:"server_url"`
	LinkCode    string `json:"link_code,omitempty"`
	ClaimSecret string `json:"claim_secret,omitempty"`
	DeviceName  string `json:"device_name,omitempty"`
}

// StampAPKFileProvisioning reads a signed APK from srcPath and returns a stamped copy
// with payload embedded in its APK Signing Block while keeping the v2/v3 signature valid.
func StampAPKFileProvisioning(srcPath string, payload APKProvisionPayload) ([]byte, error) {
	raw, err := os.ReadFile(srcPath)
	if err != nil {
		return nil, err
	}
	return StampAPKBytesProvisioning(raw, payload)
}

// StampAPKBytesProvisioning embeds payload into the APK Signing Block of a v2/v3-signed APK.
func StampAPKBytesProvisioning(apkBytes []byte, payload APKProvisionPayload) ([]byte, error) {
	payloadJSON, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}

	eocdOffset, cdOffset, err := findZipEOCD(apkBytes)
	if err != nil {
		return nil, err
	}

	sigBlockStart, pairsBytes, err := parseAPKSigBlock(apkBytes, cdOffset)
	if err != nil {
		return nil, err
	}

	// Rebuild ID-value pairs, stripping any prior Media provisioning block (0x4d454449)
	var newPairs bytes.Buffer
	pos := 0
	for pos < len(pairsBytes) {
		if pos+12 > len(pairsBytes) {
			return nil, errors.New("corrupt APK signing block pair header")
		}
		pairLen := binary.LittleEndian.Uint64(pairsBytes[pos : pos+8])
		if pairLen < 4 || uint64(pos)+8+pairLen > uint64(len(pairsBytes)) {
			return nil, errors.New("corrupt APK signing block pair length")
		}
		pairID := binary.LittleEndian.Uint32(pairsBytes[pos+8 : pos+12])
		pairEnd := pos + 8 + int(pairLen)
		if pairID != apkProvisionBlockID {
			newPairs.Write(pairsBytes[pos:pairEnd])
		}
		pos = pairEnd
	}

	// Append our new MEDI provisioning pair
	var hdr [12]byte
	binary.LittleEndian.PutUint64(hdr[0:8], uint64(4+len(payloadJSON)))
	binary.LittleEndian.PutUint32(hdr[8:12], apkProvisionBlockID)
	newPairs.Write(hdr[:])
	newPairs.Write(payloadJSON)

	// sizeOfBlock = pairs + trailing uint64(sizeOfBlock) + 16-byte magic
	newSizeOfBlock := uint64(newPairs.Len() + 8 + 16)
	newTotalBlockLen := int64(8 + newSizeOfBlock)
	oldTotalBlockLen := int64(cdOffset - sigBlockStart)
	delta := newTotalBlockLen - oldTotalBlockLen

	newCDOffset := int64(cdOffset) + delta
	if newCDOffset < 0 || newCDOffset > 0xffffffff {
		return nil, errors.New("stamped APK exceeds 4GB ZIP32 offset limit")
	}

	// Assemble stamped APK:
	// [0 .. sigBlockStart) + [new APK Signing Block] + [Central Directory .. EOCD with updated cdOffset]
	out := make([]byte, 0, int64(len(apkBytes))+delta)
	out = append(out, apkBytes[:sigBlockStart]...)

	var szBuf [8]byte
	binary.LittleEndian.PutUint64(szBuf[:], newSizeOfBlock)
	out = append(out, szBuf[:]...)
	out = append(out, newPairs.Bytes()...)
	out = append(out, szBuf[:]...)
	out = append(out, []byte(apkSigBlockMagic)...)

	// Append Central Directory + EOCD
	tailStartInOut := len(out)
	out = append(out, apkBytes[cdOffset:]...)

	// Patch centralDirOffset inside EOCD (+16 bytes from EOCD start)
	eocdRel := eocdOffset - cdOffset
	eocdPosInOut := tailStartInOut + eocdRel
	binary.LittleEndian.PutUint32(out[eocdPosInOut+16:eocdPosInOut+20], uint32(newCDOffset))

	return out, nil
}

// ReadAPKBytesProvisioning extracts an embedded APKProvisionPayload from an APK Signing Block.
func ReadAPKBytesProvisioning(apkBytes []byte) (*APKProvisionPayload, error) {
	_, cdOffset, err := findZipEOCD(apkBytes)
	if err != nil {
		return nil, err
	}
	_, pairsBytes, err := parseAPKSigBlock(apkBytes, cdOffset)
	if err != nil {
		return nil, err
	}
	pos := 0
	for pos < len(pairsBytes) {
		if pos+12 > len(pairsBytes) {
			return nil, errors.New("corrupt APK signing block pair header")
		}
		pairLen := binary.LittleEndian.Uint64(pairsBytes[pos : pos+8])
		if pairLen < 4 || uint64(pos)+8+pairLen > uint64(len(pairsBytes)) {
			return nil, errors.New("corrupt APK signing block pair length")
		}
		pairID := binary.LittleEndian.Uint32(pairsBytes[pos+8 : pos+12])
		valStart := pos + 12
		pairEnd := pos + 8 + int(pairLen)
		if pairID == apkProvisionBlockID {
			var p APKProvisionPayload
			if err := json.Unmarshal(pairsBytes[valStart:pairEnd], &p); err != nil {
				return nil, err
			}
			return &p, nil
		}
		pos = pairEnd
	}
	return nil, ErrNotFound
}

func findZipEOCD(b []byte) (eocdOffset int, cdOffset int, err error) {
	if len(b) < 22 {
		return 0, 0, errors.New("file too small to be an APK")
	}
	maxSearch := len(b) - 22
	minSearch := maxSearch - 65535
	if minSearch < 0 {
		minSearch = 0
	}
	for i := maxSearch; i >= minSearch; i-- {
		if binary.LittleEndian.Uint32(b[i:i+4]) == zipEOCDSignature {
			commentLen := int(binary.LittleEndian.Uint16(b[i+20 : i+22]))
			if i+22+commentLen == len(b) {
				cdOff := int(binary.LittleEndian.Uint32(b[i+16 : i+20]))
				if cdOff <= 0 || cdOff >= i {
					return 0, 0, errors.New("invalid ZIP central directory offset")
				}
				return i, cdOff, nil
			}
		}
	}
	return 0, 0, errors.New("ZIP EOCD signature not found")
}

func parseAPKSigBlock(b []byte, cdOffset int) (sigBlockStart int, pairsBytes []byte, err error) {
	if cdOffset < 32 {
		return 0, nil, errors.New("APK signing block missing (central directory too early)")
	}
	magic := string(b[cdOffset-16 : cdOffset])
	if magic != apkSigBlockMagic {
		return 0, nil, fmt.Errorf("APK signing block v2/v3 magic not found (got %q)", magic)
	}
	sizeOfBlock := binary.LittleEndian.Uint64(b[cdOffset-24 : cdOffset-16])
	if sizeOfBlock < 24 || sizeOfBlock > uint64(cdOffset-8) {
		return 0, nil, errors.New("invalid APK signing block size")
	}
	totalLen := int(sizeOfBlock + 8)
	start := cdOffset - totalLen
	leadingSize := binary.LittleEndian.Uint64(b[start : start+8])
	if leadingSize != sizeOfBlock {
		return 0, nil, errors.New("mismatched APK signing block leading/trailing size")
	}
	return start, b[start+8 : cdOffset-24], nil
}
