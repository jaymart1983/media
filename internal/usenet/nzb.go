package usenet

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// NZB represents a parsed Usenet NZB file.
type NZB struct {
	Title         string
	Category      string
	Password      string
	Meta          map[string]string
	Files         []NZBFile
	TotalBytes    int64
	TotalSegments int
}

// NZBFile represents a single file entry inside an NZB archive.
type NZBFile struct {
	Poster      string
	Date        int64
	Subject     string
	Filename    string
	Groups      []string
	Segments    []NZBSegment
	TotalBytes  int64
	IsPar2      bool
	IsPar2Index bool
}

// NZBSegment represents one NNTP article belonging to an NZBFile.
type NZBSegment struct {
	Bytes     int64
	Number    int
	MessageID string
}

type xmlNZB struct {
	Head struct {
		Meta []struct {
			Type  string `xml:"type,attr"`
			Value string `xml:",chardata"`
		} `xml:"meta"`
	} `xml:"head"`
	Files []struct {
		Poster   string `xml:"poster,attr"`
		Date     int64  `xml:"date,attr"`
		Subject  string `xml:"subject,attr"`
		Groups   []string `xml:"groups>group"`
		Segments []struct {
			Bytes     int64  `xml:"bytes,attr"`
			Number    int    `xml:"number,attr"`
			MessageID string `xml:",chardata"`
		} `xml:"segments>segment"`
	} `xml:"file"`
}

// ParseNZBBytes parses raw NZB XML bytes into an NZB struct.
func ParseNZBBytes(data []byte) (*NZB, error) {
	return ParseNZB(bytes.NewReader(data))
}

// ParseNZB parses an NZB XML stream, extracts sanitized filenames from subjects,
// sorts segments by number, detects PAR2 files, and calculates totals.
func ParseNZB(r io.Reader) (*NZB, error) {
	raw, err := io.ReadAll(io.LimitReader(r, 64<<20))
	if err != nil {
		return nil, fmt.Errorf("read nzb: %w", err)
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil, fmt.Errorf("empty nzb payload")
	}

	var doc xmlNZB
	dec := xml.NewDecoder(bytes.NewReader(raw))
	dec.Strict = false
	if err := dec.Decode(&doc); err != nil {
		return nil, fmt.Errorf("parse nzb xml: %w", err)
	}
	if len(doc.Files) == 0 {
		return nil, fmt.Errorf("nzb contains no files")
	}

	out := &NZB{
		Meta:  make(map[string]string, len(doc.Head.Meta)),
		Files: make([]NZBFile, 0, len(doc.Files)),
	}
	for _, m := range doc.Head.Meta {
		k := strings.ToLower(strings.TrimSpace(m.Type))
		v := strings.TrimSpace(m.Value)
		if k == "" || v == "" {
			continue
		}
		out.Meta[k] = v
		switch k {
		case "title", "name":
			if out.Title == "" {
				out.Title = v
			}
		case "category":
			if out.Category == "" {
				out.Category = v
			}
		case "password":
			if out.Password == "" {
				out.Password = v
			}
		}
	}

	usedNames := make(map[string]int, len(doc.Files))
	for idx, xf := range doc.Files {
		segs := make([]NZBSegment, 0, len(xf.Segments))
		var fileBytes int64
		for _, xs := range xf.Segments {
			msgID := strings.TrimSpace(xs.MessageID)
			msgID = strings.TrimPrefix(msgID, "<")
			msgID = strings.TrimSuffix(msgID, ">")
			if msgID == "" {
				continue
			}
			b := xs.Bytes
			if b < 0 {
				b = 0
			}
			segs = append(segs, NZBSegment{
				Bytes:     b,
				Number:    xs.Number,
				MessageID: msgID,
			})
			fileBytes += b
		}
		if len(segs) == 0 {
			continue
		}
		sort.Slice(segs, func(i, j int) bool {
			return segs[i].Number < segs[j].Number
		})

		fname := extractSubjectFilename(xf.Subject, idx+1)
		fname = deduplicateFilename(fname, usedNames)

		lower := strings.ToLower(fname)
		isPar2 := strings.HasSuffix(lower, ".par2")
		isPar2Index := isPar2 && !rxPar2Vol.MatchString(lower)

		nf := NZBFile{
			Poster:      strings.TrimSpace(xf.Poster),
			Date:        xf.Date,
			Subject:     strings.TrimSpace(xf.Subject),
			Filename:    fname,
			Groups:      xf.Groups,
			Segments:    segs,
			TotalBytes:  fileBytes,
			IsPar2:      isPar2,
			IsPar2Index: isPar2Index,
		}
		out.Files = append(out.Files, nf)
		out.TotalBytes += fileBytes
		out.TotalSegments += len(segs)
	}

	if len(out.Files) == 0 {
		return nil, fmt.Errorf("nzb contains no valid segments")
	}

	// Download data files first, then PAR2 index, then PAR2 recovery volumes.
	sort.SliceStable(out.Files, func(i, j int) bool {
		pi := fileOrderPriority(out.Files[i])
		pj := fileOrderPriority(out.Files[j])
		if pi != pj {
			return pi < pj
		}
		return out.Files[i].Filename < out.Files[j].Filename
	})

	return out, nil
}

func fileOrderPriority(f NZBFile) int {
	if !f.IsPar2 {
		return 0
	}
	if f.IsPar2Index {
		return 1
	}
	return 2
}

// DataFiles returns all non-PAR2 files in the NZB.
func (n *NZB) DataFiles() []NZBFile {
	out := make([]NZBFile, 0, len(n.Files))
	for _, f := range n.Files {
		if !f.IsPar2 {
			out = append(out, f)
		}
	}
	return out
}

// Par2Files returns all PAR2 verification/recovery files in the NZB.
func (n *NZB) Par2Files() []NZBFile {
	out := make([]NZBFile, 0)
	for _, f := range n.Files {
		if f.IsPar2 {
			out = append(out, f)
		}
	}
	return out
}

// Par2RecoveryBytes estimates the total PAR2 volume bytes available for repair.
func (n *NZB) Par2RecoveryBytes() int64 {
	var total int64
	for _, f := range n.Files {
		if f.IsPar2 && !f.IsPar2Index {
			total += f.TotalBytes
		}
	}
	return total
}

var (
	rxQuoted      = regexp.MustCompile(`"([^"]+)"`)
	rxPar2Vol     = regexp.MustCompile(`(?i)\.vol\d+\+\d+\.par2$`)
	rxSubjectPart = regexp.MustCompile(`(?i)\s*(?:yenc\b.*|\(\d+/\d+\)|\[\d+/\d+\])\s*`)
	rxUnsafeChars = regexp.MustCompile(`[<>:"/\\|?*\x00-\x1f]`)
)

func extractSubjectFilename(subject string, fallbackIdx int) string {
	s := strings.TrimSpace(subject)
	if s != "" {
		// Prefer quoted filename with an extension (standard Usenet format: `... "file.part01.rar" yEnc (1/50)`)
		matches := rxQuoted.FindAllStringSubmatch(s, -1)
		best := ""
		for _, m := range matches {
			cand := sanitizeNZBFilename(m[1])
			if cand == "" {
				continue
			}
			if best == "" || strings.Contains(cand, ".") {
				best = cand
			}
		}
		if best != "" {
			return best
		}

		// Fallback: strip yEnc / part counters and pick last token with an extension
		cleaned := rxSubjectPart.ReplaceAllString(s, " ")
		fields := strings.Fields(cleaned)
		for i := len(fields) - 1; i >= 0; i-- {
			cand := sanitizeNZBFilename(strings.Trim(fields[i], "[]()-"))
			if strings.Contains(cand, ".") && len(cand) > 2 {
				return cand
			}
		}
		if cand := sanitizeNZBFilename(cleaned); cand != "" {
			return cand
		}
	}
	return fmt.Sprintf("file_%03d.bin", fallbackIdx)
}

func sanitizeNZBFilename(raw string) string {
	s := strings.TrimSpace(raw)
	s = strings.ReplaceAll(s, "\\", "/")
	s = filepath.Base(s)
	s = rxUnsafeChars.ReplaceAllString(s, "_")
	s = strings.Trim(s, ". ")
	if s == "" || s == "." || s == ".." {
		return ""
	}
	if len(s) > 200 {
		ext := filepath.Ext(s)
		if len(ext) > 16 {
			ext = ""
		}
		s = s[:200-len(ext)] + ext
	}
	return s
}

func deduplicateFilename(name string, used map[string]int) string {
	key := strings.ToLower(name)
	count := used[key]
	used[key] = count + 1
	if count == 0 {
		return name
	}
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	return fmt.Sprintf("%s_%d%s", stem, count, ext)
}
