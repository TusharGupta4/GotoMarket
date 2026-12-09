package businessdocs

import (
	"archive/zip"
	"bytes"
	"compress/zlib"
	"encoding/ascii85"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"path"
	"strconv"
	"strings"
	"unicode/utf8"
)

// DetectedType is the validated upload kind after extension + magic-byte checks.
type DetectedType string

const (
	TypeTXT  DetectedType = "txt"
	TypeMD   DetectedType = "md"
	TypeDOCX DetectedType = "docx"
	TypePDF  DetectedType = "pdf"
)

// DetectType allowlists extension and verifies magic bytes.
func DetectType(filename string, head []byte) (DetectedType, string, error) {
	ext := strings.ToLower(path.Ext(filename))
	ct := ""
	switch ext {
	case ".txt":
		ct = "text/plain"
		if looksBinary(head) {
			return "", "", fmt.Errorf("%w: text file looks binary", ErrUnsupported)
		}
		return TypeTXT, ct, nil
	case ".md", ".markdown":
		ct = "text/markdown"
		if looksBinary(head) {
			return "", "", fmt.Errorf("%w: markdown looks binary", ErrUnsupported)
		}
		return TypeMD, ct, nil
	case ".docx":
		ct = "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
		if !bytes.HasPrefix(head, []byte("PK")) {
			return "", "", fmt.Errorf("%w: docx missing ZIP magic", ErrInvalidUpload)
		}
		return TypeDOCX, ct, nil
	case ".pdf":
		ct = "application/pdf"
		if !bytes.Contains(head[:min(len(head), 1024)], []byte("%PDF")) {
			return "", "", fmt.Errorf("%w: pdf missing %%PDF magic", ErrInvalidUpload)
		}
		return TypePDF, ct, nil
	default:
		return "", "", fmt.Errorf("%w: allowlist is .pdf .md .txt .docx", ErrUnsupported)
	}
}

func looksBinary(b []byte) bool {
	if len(b) == 0 {
		return false
	}
	n := min(len(b), 512)
	nul := 0
	for i := 0; i < n; i++ {
		if b[i] == 0 {
			nul++
		}
	}
	return nul > 0
}

// ExtractText parses bytes into plain text with expansion/size caps.
func ExtractText(filename string, data []byte) (text string, contentType string, err error) {
	if int64(len(data)) > MaxUploadBytes {
		return "", "", ErrTooLarge
	}
	kind, ct, err := DetectType(filename, data)
	if err != nil {
		return "", "", err
	}
	switch kind {
	case TypeTXT, TypeMD:
		if !utf8.Valid(data) {
			// Best-effort: drop invalid sequences.
			text = strings.ToValidUTF8(string(data), "")
		} else {
			text = string(data)
		}
	case TypeDOCX:
		text, err = extractDOCX(data)
	case TypePDF:
		text, err = extractPDF(data)
	default:
		err = ErrUnsupported
	}
	if err != nil {
		return "", ct, err
	}
	text = strings.TrimSpace(text)
	if len([]rune(text)) > MaxExtractedChars {
		text = string([]rune(text)[:MaxExtractedChars])
	}
	return text, ct, nil
}

func extractDOCX(data []byte) (string, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrInvalidUpload, err)
	}
	if len(zr.File) > MaxZipEntries {
		return "", fmt.Errorf("%w: too many zip entries", ErrInvalidUpload)
	}
	var totalUncompressed int64
	var docFile *zip.File
	for _, f := range zr.File {
		if int64(f.UncompressedSize64) > MaxZipEntryBytes {
			return "", fmt.Errorf("%w: zip entry too large", ErrInvalidUpload)
		}
		totalUncompressed += int64(f.UncompressedSize64)
		if totalUncompressed > MaxZipTotalBytes {
			return "", fmt.Errorf("%w: zip expansion too large", ErrInvalidUpload)
		}
		if path.Clean(f.Name) == "word/document.xml" {
			docFile = f
		}
	}
	if int64(len(data)) > 0 && totalUncompressed/int64(len(data)) > MaxZipExpandRatio && totalUncompressed > 1<<20 {
		return "", fmt.Errorf("%w: zip expansion ratio too high", ErrInvalidUpload)
	}
	if docFile == nil {
		return "", fmt.Errorf("%w: docx missing word/document.xml", ErrInvalidUpload)
	}
	rc, err := docFile.Open()
	if err != nil {
		return "", err
	}
	defer rc.Close()
	limited := io.LimitReader(rc, MaxZipEntryBytes+1)
	raw, err := io.ReadAll(limited)
	if err != nil {
		return "", err
	}
	if int64(len(raw)) > MaxZipEntryBytes {
		return "", fmt.Errorf("%w: document.xml too large", ErrInvalidUpload)
	}
	return docxXMLText(raw), nil
}

func docxXMLText(raw []byte) string {
	dec := xml.NewDecoder(bytes.NewReader(raw))
	var b strings.Builder
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if t.Name.Local == "tab" {
				b.WriteByte('\t')
			}
			if t.Name.Local == "br" || t.Name.Local == "cr" {
				b.WriteByte('\n')
			}
		case xml.CharData:
			b.Write(t)
		case xml.EndElement:
			if t.Name.Local == "p" {
				b.WriteByte('\n')
			}
		}
	}
	return b.String()
}

// extractPDF pulls literal strings from PDF content streams, decoding bounded
// /ASCII85Decode and /FlateDecode streams in filter order without scanning raw
// compressed binary streams as ordinary text.
func extractPDF(data []byte) (string, error) {
	if !bytes.Contains(data[:min(len(data), 1024)], []byte("%PDF")) {
		return "", fmt.Errorf("%w: not a pdf", ErrInvalidUpload)
	}
	var b strings.Builder
	var totalDecoded int64
	streamCount := 0
	pos := 0
	for pos < len(data) && b.Len() < MaxExtractedChars*4 {
		startIdx, bodyStart, bodyEnd, dictBytes, ok := findNextPDFStream(data, pos)
		if !ok {
			extractPDFLiterals(data[pos:], &b, true)
			break
		}
		if startIdx > pos {
			extractPDFLiterals(data[pos:startIdx], &b, true)
		}
		pos = bodyEnd + len("endstream")
		if pos > len(data) {
			pos = len(data)
		}

		streamCount++
		if streamCount > MaxPDFStreams {
			return "", fmt.Errorf("%w: too many pdf streams", ErrInvalidUpload)
		}

		filters := parsePDFFilters(dictBytes)
		body := data[bodyStart:bodyEnd]
		if len(filters) == 0 {
			if !isNonTextPDFDict(dictBytes) {
				extractPDFLiterals(body, &b, false)
			}
			continue
		}
		if isNonTextPDFDict(dictBytes) {
			continue
		}
		decoded, err := decodePDFStream(body, filters, &totalDecoded)
		if err != nil {
			if errors.Is(err, ErrInvalidUpload) {
				return "", err
			}
			// Unsupported filter or malformed stream: skip gracefully without scanning binary bytes.
			continue
		}
		extractPDFLiterals(decoded, &b, false)
	}
	out := collapseSpace(b.String())
	if strings.TrimSpace(out) == "" {
		return "", fmt.Errorf("%w: could not extract text from pdf", ErrInvalidUpload)
	}
	return out, nil
}

var errUnsupportedStream = errors.New("unsupported or malformed pdf stream")

func findNextPDFStream(data []byte, from int) (dictStart, bodyStart, bodyEnd int, dictBytes []byte, ok bool) {
	search := from
	for search < len(data) {
		rel := bytes.Index(data[search:], []byte("stream"))
		if rel < 0 {
			return 0, 0, 0, nil, false
		}
		idx := search + rel
		// Must be a standalone keyword preceded by whitespace or '>' (end of <<...>>).
		if idx > 0 && data[idx-1] != '>' && !isPDFWS(data[idx-1]) {
			search = idx + len("stream")
			continue
		}
		after := idx + len("stream")
		if after >= len(data) {
			return 0, 0, 0, nil, false
		}
		switch {
		case bytes.HasPrefix(data[after:], []byte("\r\n")):
			bodyStart = after + 2
		case data[after] == '\n' || data[after] == '\r':
			bodyStart = after + 1
		default:
			search = after
			continue
		}
		endRel := bytes.Index(data[bodyStart:], []byte("endstream"))
		if endRel < 0 {
			return 0, 0, 0, nil, false
		}
		bodyEnd = bodyStart + endRel
		dictBytes = findPrecedingPDFDict(data, from, idx)
		return idx, bodyStart, bodyEnd, dictBytes, true
	}
	return 0, 0, 0, nil, false
}

func findPrecedingPDFDict(data []byte, minStart, streamIdx int) []byte {
	j := streamIdx - 1
	for j >= minStart && isPDFWS(data[j]) {
		j--
	}
	if j < minStart+1 || data[j] != '>' || data[j-1] != '>' {
		return nil
	}
	limit := max(minStart, j-4096)
	depth := 0
	for i := j; i >= limit+1; i-- {
		if data[i] == '>' && data[i-1] == '>' {
			depth++
			i--
			continue
		}
		if data[i] == '<' && data[i-1] == '<' {
			depth--
			if depth == 0 {
				return data[i-1 : j+1]
			}
			i--
		}
	}
	return nil
}

func parsePDFFilters(dict []byte) []string {
	if len(dict) == 0 {
		return nil
	}
	idx := bytes.Index(dict, []byte("/Filter"))
	if idx < 0 {
		return nil
	}
	rest := bytes.TrimSpace(dict[idx+len("/Filter"):])
	if len(rest) == 0 {
		return nil
	}
	if rest[0] == '[' {
		end := bytes.IndexByte(rest, ']')
		if end < 0 {
			return nil
		}
		return parsePDFNameList(rest[1:end])
	}
	names := parsePDFNameList(rest)
	if len(names) > 0 {
		return names[:1]
	}
	return nil
}

func parsePDFNameList(b []byte) []string {
	var out []string
	i := 0
	for i < len(b) {
		if b[i] != '/' {
			i++
			continue
		}
		i++
		start := i
		for i < len(b) && !isPDFWS(b[i]) && b[i] != '/' && b[i] != '[' && b[i] != ']' && b[i] != '<' && b[i] != '>' {
			i++
		}
		if i > start {
			out = append(out, string(b[start:i]))
		}
	}
	return out
}

func isNonTextPDFDict(dict []byte) bool {
	if len(dict) == 0 {
		return false
	}
	return bytes.Contains(dict, []byte("/Subtype /Image")) ||
		bytes.Contains(dict, []byte("/Subtype/Image")) ||
		bytes.Contains(dict, []byte("/Length1"))
}

func decodePDFStream(raw []byte, filters []string, totalDecoded *int64) ([]byte, error) {
	cur := raw
	for _, f := range filters {
		switch f {
		case "ASCII85Decode", "A85":
			d, err := decodeASCII85Bounded(cur, MaxPDFStreamBytes)
			if err != nil {
				return nil, err
			}
			cur = d
		case "FlateDecode", "Fl":
			d, err := decodeFlateBounded(cur, MaxPDFStreamBytes)
			if err != nil {
				return nil, err
			}
			cur = d
		default:
			return nil, fmt.Errorf("%w: %s", errUnsupportedStream, f)
		}
		*totalDecoded += int64(len(cur))
		if *totalDecoded > MaxPDFTotalDecodedBytes {
			return nil, fmt.Errorf("%w: pdf total decoded expansion too large", ErrInvalidUpload)
		}
	}
	return cur, nil
}

func decodeASCII85Bounded(raw []byte, maxBytes int64) ([]byte, error) {
	s := bytes.TrimSpace(raw)
	s = bytes.TrimSuffix(s, []byte("~>"))
	// Strip PDF whitespace inside ASCII85 stream so ascii85.NewDecoder sees clean digits.
	cleaned := make([]byte, 0, len(s))
	for _, c := range s {
		if !isPDFWS(c) {
			cleaned = append(cleaned, c)
		}
	}
	if len(cleaned) == 0 {
		return nil, errUnsupportedStream
	}
	dec := ascii85.NewDecoder(bytes.NewReader(cleaned))
	out, err := io.ReadAll(io.LimitReader(dec, maxBytes+1))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", errUnsupportedStream, err)
	}
	if int64(len(out)) > maxBytes {
		return nil, fmt.Errorf("%w: pdf stream expansion too large", ErrInvalidUpload)
	}
	return out, nil
}

func decodeFlateBounded(raw []byte, maxBytes int64) ([]byte, error) {
	// Trim optional leading/trailing newlines around compressed stream bytes.
	s := bytes.TrimLeft(raw, "\r\n")
	zr, err := zlib.NewReader(bytes.NewReader(s))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", errUnsupportedStream, err)
	}
	defer zr.Close()
	out, err := io.ReadAll(io.LimitReader(zr, maxBytes+1))
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("%w: %v", errUnsupportedStream, err)
	}
	if int64(len(out)) > maxBytes {
		return nil, fmt.Errorf("%w: pdf stream expansion too large", ErrInvalidUpload)
	}
	return out, nil
}

func isPDFWS(c byte) bool {
	return c == ' ' || c == '\t' || c == '\r' || c == '\n' || c == '\f' || c == 0
}

func extractPDFLiterals(data []byte, b *strings.Builder, skipMeta bool) {
	i := 0
	for i < len(data) && b.Len() < MaxExtractedChars*4 {
		if skipMeta && data[i] == '/' {
			if isSkippedMetaKey(data[i:]) {
				// Advance past key and its immediate literal value if present.
				j := i + 1
				for j < len(data) && !isPDFWS(data[j]) && data[j] != '(' {
					j++
				}
				for j < len(data) && isPDFWS(data[j]) {
					j++
				}
				if j < len(data) && data[j] == '(' {
					_, next, ok := readPDFLiteral(data, j)
					if ok {
						i = next
						continue
					}
				}
			}
		}
		if data[i] == '(' {
			s, next, ok := readPDFLiteral(data, i)
			if ok {
				b.WriteString(s)
				b.WriteByte(' ')
				i = next
				continue
			}
		}
		i++
	}
}

func isSkippedMetaKey(b []byte) bool {
	for _, k := range [][]byte{[]byte("/Producer"), []byte("/CreationDate"), []byte("/ModDate"), []byte("/Creator")} {
		if bytes.HasPrefix(b, k) {
			return true
		}
	}
	return false
}

func readPDFLiteral(data []byte, start int) (string, int, bool) {
	if start >= len(data) || data[start] != '(' {
		return "", start, false
	}
	var b strings.Builder
	depth := 0
	i := start
	for i < len(data) {
		c := data[i]
		if c == '\\' && i+1 < len(data) {
			esc := data[i+1]
			switch {
			case esc == 'n':
				b.WriteByte('\n')
				i += 2
			case esc == 'r':
				b.WriteByte('\r')
				i += 2
			case esc == 't':
				b.WriteByte('\t')
				i += 2
			case esc == 'b' || esc == 'f':
				i += 2
			case esc == '\r':
				i += 2
				if i < len(data) && data[i] == '\n' {
					i++
				}
			case esc == '\n':
				i += 2
			case esc == '(' || esc == ')' || esc == '\\':
				b.WriteByte(esc)
				i += 2
			case esc >= '0' && esc <= '7':
				end := min(len(data), i+4)
				k := i + 1
				for k < end && data[k] >= '0' && data[k] <= '7' {
					k++
				}
				if v, err := strconv.ParseUint(string(data[i+1:k]), 8, 8); err == nil {
					writePDFByte(&b, byte(v))
				}
				i = k
			default:
				b.WriteByte(esc)
				i += 2
			}
			continue
		}
		if c == '(' {
			depth++
			if depth > 1 {
				b.WriteByte(c)
			}
			i++
			continue
		}
		if c == ')' {
			depth--
			if depth == 0 {
				return b.String(), i + 1, true
			}
			b.WriteByte(c)
			i++
			continue
		}
		if c < 32 && c != '\n' && c != '\r' && c != '\t' {
			// Likely binary stream noise — abort this literal.
			return "", start + 1, false
		}
		writePDFByte(&b, c)
		i++
		if b.Len() > 8<<10 {
			return "", start + 1, false
		}
	}
	return "", start + 1, false
}

func writePDFByte(b *strings.Builder, c byte) {
	switch c {
	case 0x7f:
		b.WriteString(" - ")
	case 0x85:
		b.WriteString("...")
	case 0x91, 0x92:
		b.WriteByte('\'')
	case 0x93, 0x94:
		b.WriteByte('"')
	case 0x96, 0x97:
		b.WriteByte('-')
	default:
		if c >= 0x20 && c <= 0x7e || c == '\n' || c == '\r' || c == '\t' {
			b.WriteByte(c)
		} else if c >= 0xa0 {
			b.WriteRune(rune(c))
		}
	}
}

func collapseSpace(s string) string {
	return strings.Join(strings.Fields(s), " ")
}
