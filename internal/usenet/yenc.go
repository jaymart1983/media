package usenet

import (
	"bytes"
	"errors"
	"fmt"
	"hash/crc32"
	"strconv"
	"strings"
)

var (
	// ErrNotYEnc indicates the article payload did not contain a valid =ybegin header.
	ErrNotYEnc = errors.New("payload is not yEnc encoded")
	// ErrCRCMismatch indicates decoded bytes failed CRC32 / pcrc32 integrity verification.
	ErrCRCMismatch = errors.New("yEnc CRC32 mismatch")
	// ErrSizeMismatch indicates decoded byte length did not match =yend size.
	ErrSizeMismatch = errors.New("yEnc decoded size mismatch")
)

// YEncPart holds the decoded binary payload and header metadata of one yEnc article.
type YEncPart struct {
	Name           string
	FileSize       int64
	LineLength     int
	Part           int
	TotalParts     int
	Begin          int64 // 1-based inclusive start byte from =ypart (1 for single-part)
	End            int64 // 1-based inclusive end byte from =ypart
	Data           []byte
	CRC32          uint32
	ExpectedCRC32  uint32
	HasExpectedCRC bool
	Verified       bool
}

// Offset returns the 0-based byte offset for positioned WriteAt file assembly.
func (p *YEncPart) Offset() int64 {
	if p == nil || p.Begin <= 1 {
		return 0
	}
	return p.Begin - 1
}

// DecodeYEnc decodes a single-part or multi-part yEnc article body and verifies pcrc32/crc32.
func DecodeYEnc(raw []byte) (*YEncPart, error) {
	if len(raw) == 0 {
		return nil, ErrNotYEnc
	}

	part := &YEncPart{Begin: 1}
	inBody := false
	foundBegin := false
	foundEnd := false

	// Estimate output capacity to avoid reallocations.
	decoded := make([]byte, 0, len(raw))
	var expectedSize int64 = -1

	pos := 0
	n := len(raw)
	for pos < n {
		// Find next line ending (\n or \r\n)
		lineStart := pos
		lineEnd := n
		for pos < n {
			if raw[pos] == '\n' {
				lineEnd = pos
				pos++
				break
			}
			pos++
		}
		// Strip trailing \r
		if lineEnd > lineStart && raw[lineEnd-1] == '\r' {
			lineEnd--
		}
		line := raw[lineStart:lineEnd]

		if !foundBegin {
			if bytes.HasPrefix(line, []byte("=ybegin ")) {
				parseYBegin(string(line), part)
				foundBegin = true
				inBody = true
			}
			continue
		}

		if bytes.HasPrefix(line, []byte("=ypart ")) {
			parseYPart(string(line), part)
			continue
		}

		if bytes.HasPrefix(line, []byte("=yend ")) {
			parseYEnd(string(line), part, &expectedSize)
			foundEnd = true
			break
		}

		if !inBody {
			continue
		}

		// Decode yEnc line bytes
		for i := 0; i < len(line); i++ {
			b := line[i]
			if b == '=' {
				i++
				if i >= len(line) {
					break
				}
				b = line[i] - 64
			}
			decoded = append(decoded, b-42)
		}
	}

	if !foundBegin {
		return nil, ErrNotYEnc
	}
	if !foundEnd {
		return nil, fmt.Errorf("yEnc article missing =yend trailer")
	}

	part.Data = decoded
	part.CRC32 = crc32.ChecksumIEEE(decoded)

	if expectedSize >= 0 && int64(len(decoded)) != expectedSize {
		return part, fmt.Errorf("%w: got %d bytes, expected %d", ErrSizeMismatch, len(decoded), expectedSize)
	}

	if part.HasExpectedCRC {
		if part.CRC32 != part.ExpectedCRC32 {
			return part, fmt.Errorf("%w: got %08x, expected %08x", ErrCRCMismatch, part.CRC32, part.ExpectedCRC32)
		}
		part.Verified = true
	}

	if part.End == 0 && len(decoded) > 0 {
		part.End = part.Offset() + int64(len(decoded))
	}

	return part, nil
}

func parseYBegin(line string, p *YEncPart) {
	// `=ybegin part=1 total=10 line=128 size=12345 name=some file.mkv`
	rest := strings.TrimPrefix(line, "=ybegin ")
	// Extract name= last because filenames can contain spaces
	if idx := strings.Index(rest, "name="); idx >= 0 {
		p.Name = strings.TrimSpace(rest[idx+5:])
		rest = strings.TrimSpace(rest[:idx])
	}
	for _, tok := range strings.Fields(rest) {
		k, v, ok := strings.Cut(tok, "=")
		if !ok {
			continue
		}
		switch k {
		case "line":
			p.LineLength, _ = strconv.Atoi(v)
		case "size":
			p.FileSize, _ = strconv.ParseInt(v, 10, 64)
		case "part":
			p.Part, _ = strconv.Atoi(v)
		case "total":
			p.TotalParts, _ = strconv.Atoi(v)
		}
	}
}

func parseYPart(line string, p *YEncPart) {
	rest := strings.TrimPrefix(line, "=ypart ")
	for _, tok := range strings.Fields(rest) {
		k, v, ok := strings.Cut(tok, "=")
		if !ok {
			continue
		}
		switch k {
		case "begin":
			p.Begin, _ = strconv.ParseInt(v, 10, 64)
		case "end":
			p.End, _ = strconv.ParseInt(v, 10, 64)
		}
	}
}

func parseYEnd(line string, p *YEncPart, expectedSize *int64) {
	rest := strings.TrimPrefix(line, "=yend ")
	var crc32Val, pcrc32Val uint32
	var hasCRC, hasPCRC bool
	for _, tok := range strings.Fields(rest) {
		k, v, ok := strings.Cut(tok, "=")
		if !ok {
			continue
		}
		switch k {
		case "size":
			if sz, err := strconv.ParseInt(v, 10, 64); err == nil {
				*expectedSize = sz
			}
		case "pcrc32":
			if parsed, err := strconv.ParseUint(strings.TrimLeft(v, "0x"), 16, 32); err == nil {
				pcrc32Val = uint32(parsed)
				hasPCRC = true
			} else if strings.Trim(v, "0") == "" && v != "" {
				pcrc32Val = 0
				hasPCRC = true
			}
		case "crc32":
			if parsed, err := strconv.ParseUint(strings.TrimLeft(v, "0x"), 16, 32); err == nil {
				crc32Val = uint32(parsed)
				hasCRC = true
			} else if strings.Trim(v, "0") == "" && v != "" {
				crc32Val = 0
				hasCRC = true
			}
		}
	}
	// For multipart articles, pcrc32 is the per-part CRC32; for single-part, crc32 is the full file CRC32.
	if hasPCRC {
		p.ExpectedCRC32 = pcrc32Val
		p.HasExpectedCRC = true
	} else if hasCRC && p.Part == 0 {
		p.ExpectedCRC32 = crc32Val
		p.HasExpectedCRC = true
	}
}

// EncodeYEnc encodes raw binary data into a valid yEnc article (single-part when total <= 1,
// multi-part with =ypart and pcrc32 when total > 1). Useful for testing and round-trip verification.
func EncodeYEnc(name string, data []byte, part, total int, beginOffset int64, totalFileSize int64) []byte {
	var buf bytes.Buffer
	lineLen := 128
	if totalFileSize <= 0 {
		totalFileSize = int64(len(data))
	}
	if total > 1 {
		fmt.Fprintf(&buf, "=ybegin part=%d total=%d line=%d size=%d name=%s\r\n", part, total, lineLen, totalFileSize, name)
		fmt.Fprintf(&buf, "=ypart begin=%d end=%d\r\n", beginOffset+1, beginOffset+int64(len(data)))
	} else {
		fmt.Fprintf(&buf, "=ybegin line=%d size=%d name=%s\r\n", lineLen, totalFileSize, name)
	}

	col := 0
	for _, b := range data {
		enc := b + 42
		needEscape := enc == 0x00 || enc == '\r' || enc == '\n' || enc == '=' || (col == 0 && enc == '.')
		if needEscape {
			buf.WriteByte('=')
			buf.WriteByte(enc + 64)
			col += 2
		} else {
			buf.WriteByte(enc)
			col++
		}
		if col >= lineLen {
			buf.WriteString("\r\n")
			col = 0
		}
	}
	if col > 0 {
		buf.WriteString("\r\n")
	}

	sum := crc32.ChecksumIEEE(data)
	if total > 1 {
		fmt.Fprintf(&buf, "=yend size=%d part=%d pcrc32=%08x\r\n", len(data), part, sum)
	} else {
		fmt.Fprintf(&buf, "=yend size=%d crc32=%08x\r\n", len(data), sum)
	}
	return buf.Bytes()
}
