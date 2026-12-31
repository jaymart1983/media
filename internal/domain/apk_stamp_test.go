package domain

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func buildSyntheticSignedAPK(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	// Fake ZIP entry data (section 1)
	buf.WriteString("PK\x03\x04fake-zip-entry-bytes-for-testing-apk-sig-block-v2")

	// Existing APK Signing Block with a dummy v2 sig pair (0x7109871a)
	var pairs bytes.Buffer
	dummySig := []byte("dummy-v2-signature-bytes")
	var ph [12]byte
	binary.LittleEndian.PutUint64(ph[0:8], uint64(4+len(dummySig)))
	binary.LittleEndian.PutUint32(ph[8:12], 0x7109871a)
	pairs.Write(ph[:])
	pairs.Write(dummySig)

	sizeOfBlock := uint64(pairs.Len() + 8 + 16)
	var sz [8]byte
	binary.LittleEndian.PutUint64(sz[:], sizeOfBlock)
	buf.Write(sz[:])
	buf.Write(pairs.Bytes())
	buf.Write(sz[:])
	buf.WriteString(apkSigBlockMagic)

	cdOffset := uint32(buf.Len())
	// Fake Central Directory
	cdBytes := []byte("PK\x01\x02fake-central-directory")
	buf.Write(cdBytes)

	// Valid 22-byte EOCD
	var eocd [22]byte
	binary.LittleEndian.PutUint32(eocd[0:4], zipEOCDSignature)
	binary.LittleEndian.PutUint32(eocd[12:16], uint32(len(cdBytes)))
	binary.LittleEndian.PutUint32(eocd[16:20], cdOffset)
	binary.LittleEndian.PutUint16(eocd[20:22], 0)
	buf.Write(eocd[:])
	return buf.Bytes()
}

func TestStampAndReadAPKProvisioningRoundTrip(t *testing.T) {
	orig := buildSyntheticSignedAPK(t)
	want := APKProvisionPayload{
		ServerURL:   "https://example.invalid",
		LinkCode:    "4829",
		ClaimSecret: "clm_testsecret123",
		DeviceName:  "Living Room TV",
	}

	stamped, err := StampAPKBytesProvisioning(orig, want)
	if err != nil {
		t.Fatalf("StampAPKBytesProvisioning failed: %v", err)
	}
	got, err := ReadAPKBytesProvisioning(stamped)
	if err != nil {
		t.Fatalf("ReadAPKBytesProvisioning failed: %v", err)
	}
	if *got != want {
		t.Fatalf("round-trip mismatch: got %+v, want %+v", *got, want)
	}

	// Re-stamping must replace cleanly without duplicating the block
	want2 := APKProvisionPayload{
		ServerURL:   "https://example2.invalid",
		LinkCode:    "1357",
		ClaimSecret: "clm_second456",
		DeviceName:  "Bedroom TV",
	}
	restamped, err := StampAPKBytesProvisioning(stamped, want2)
	if err != nil {
		t.Fatalf("re-stamp failed: %v", err)
	}
	got2, err := ReadAPKBytesProvisioning(restamped)
	if err != nil {
		t.Fatalf("read re-stamped failed: %v", err)
	}
	if *got2 != want2 {
		t.Fatalf("re-stamp mismatch: got %+v, want %+v", *got2, want2)
	}
}
