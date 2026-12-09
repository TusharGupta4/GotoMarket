package businessdocs

import (
	"archive/zip"
	"bytes"
	"compress/zlib"
	"encoding/ascii85"
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestDetectTypeAllowlistAndMagic(t *testing.T) {
	if _, _, err := DetectType("note.txt", []byte("hello")); err != nil {
		t.Fatal(err)
	}
	if _, _, err := DetectType("note.md", []byte("# hi")); err != nil {
		t.Fatal(err)
	}
	if _, _, err := DetectType("x.pdf", []byte("%PDF-1.4")); err != nil {
		t.Fatal(err)
	}
	if _, _, err := DetectType("x.docx", []byte("PK\x03\x04rest")); err != nil {
		t.Fatal(err)
	}
	if _, _, err := DetectType("x.exe", []byte("MZ")); err == nil {
		t.Fatal("expected unsupported")
	}
	if _, _, err := DetectType("x.pdf", []byte("notpdf")); err == nil {
		t.Fatal("expected bad magic")
	}
}

func TestExtractTextTXTAndDOCX(t *testing.T) {
	text, ct, err := ExtractText("readme.txt", []byte("Academics Management Module helps universities."))
	if err != nil || ct != "text/plain" || text == "" {
		t.Fatalf("txt: ct=%q text=%q err=%v", ct, text, err)
	}

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create("word/document.xml")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = w.Write([]byte(`<?xml version="1.0"?><w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:t>Academics module</w:t></w:r></w:p></w:body></w:document>`))
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	text, ct, err = ExtractText("brochure.docx", buf.Bytes())
	if err != nil || text == "" || ct == "" {
		t.Fatalf("docx: ct=%q text=%q err=%v", ct, text, err)
	}
	if !bytes.Contains([]byte(text), []byte("Academics module")) {
		t.Fatalf("missing text: %q", text)
	}
}

func TestExtractPDFLiterals(t *testing.T) {
	data := []byte("%PDF-1.4\nBT (Hello Product Fit) Tj ET\n")
	text, _, err := ExtractText("x.pdf", data)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains([]byte(text), []byte("Hello Product Fit")) {
		t.Fatalf("got %q", text)
	}
}

func TestZipEntryCapRejected(t *testing.T) {
	// Oversized uncompressed claim is rewritten by archive/zip on Close, so exercise
	// the entry-count cap instead (still a zip-bomb class denial).
	old := MaxZipEntries
	MaxZipEntries = 2
	defer func() { MaxZipEntries = old }()

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, name := range []string{"a.txt", "b.txt", "word/document.xml"} {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte("<w:t>x</w:t>"))
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if _, _, err := ExtractText("bomb.docx", buf.Bytes()); err == nil {
		t.Fatal("expected rejection")
	}
}

func zlibCompress(t *testing.T, s string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zlib.NewWriter(&buf)
	if _, err := zw.Write([]byte(s)); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func ascii85Encode(src []byte) []byte {
	dst := make([]byte, ascii85.MaxEncodedLen(len(src)))
	n := ascii85.Encode(dst, src)
	return append(dst[:n], []byte("~>")...)
}

func TestExtractPDFASCII85AndFlateDecode(t *testing.T) {
	z := zlibCompress(t, "BT (01. Academics Management) Tj (Manage the institution\\222s curriculum) Tj ET")
	a85 := ascii85Encode(z)
	pdf := fmt.Sprintf("%%PDF-1.4\n1 0 obj << /Producer (ReportLab) >> endobj\n2 0 obj << /Filter [ /ASCII85Decode /FlateDecode ] /Length %d >>\nstream\n%s\nendstream\nendobj\n", len(a85), string(a85))

	text, _, err := ExtractText("catalogue.pdf", []byte(pdf))
	if err != nil {
		t.Fatalf("ExtractText: %v", err)
	}
	if !strings.Contains(text, "01. Academics Management") || !strings.Contains(text, "institution's curriculum") {
		t.Fatalf("unexpected extracted text: %q", text)
	}
	if strings.Contains(text, "ReportLab") {
		t.Fatalf("producer metadata should be skipped: %q", text)
	}
}

func TestExtractPDFFlateDecodeAndMultiPage(t *testing.T) {
	p1 := zlibCompress(t, "BT (Page 1: Attendance Tracking) Tj ET")
	p2 := zlibCompress(t, "BT (Page 2: Examination Management) Tj ET")
	var pdf bytes.Buffer
	pdf.WriteString("%PDF-1.4\n")
	fmt.Fprintf(&pdf, "1 0 obj << /Filter /FlateDecode /Length %d >>\nstream\n", len(p1))
	pdf.Write(p1)
	pdf.WriteString("\nendstream\nendobj\n")
	fmt.Fprintf(&pdf, "2 0 obj << /Filter /FlateDecode /Length %d >>\nstream\n", len(p2))
	pdf.Write(p2)
	pdf.WriteString("\nendstream\nendobj\n")

	text, _, err := ExtractText("multipage.pdf", pdf.Bytes())
	if err != nil {
		t.Fatalf("ExtractText: %v", err)
	}
	if !strings.Contains(text, "Page 1: Attendance Tracking") || !strings.Contains(text, "Page 2: Examination Management") {
		t.Fatalf("missing multipage text: %q", text)
	}
}

func TestExtractPDFMalformedAndUnsupportedStreams(t *testing.T) {
	good := zlibCompress(t, "BT (Valid Module Content) Tj ET")
	var pdf bytes.Buffer
	pdf.WriteString("%PDF-1.4\n")
	// Malformed flate stream containing '(' bytes that must not be scanned as raw text.
	pdf.WriteString("1 0 obj << /Filter /FlateDecode /Length 24 >>\nstream\n(RAW_GARBAGE_NOISE_123)\nendstream\nendobj\n")
	// Unsupported image stream containing '(' bytes that must be skipped.
	pdf.WriteString("2 0 obj << /Subtype /Image /Filter /DCTDecode /Length 20 >>\nstream\n(IMAGE_BINARY_NOISE)\nendstream\nendobj\n")
	// Valid stream after bad ones.
	fmt.Fprintf(&pdf, "3 0 obj << /Filter /FlateDecode /Length %d >>\nstream\n", len(good))
	pdf.Write(good)
	pdf.WriteString("\nendstream\nendobj\n")

	text, _, err := ExtractText("mixed.pdf", pdf.Bytes())
	if err != nil {
		t.Fatalf("ExtractText: %v", err)
	}
	if !strings.Contains(text, "Valid Module Content") {
		t.Fatalf("missing valid content: %q", text)
	}
	if strings.Contains(text, "RAW_GARBAGE_NOISE_123") || strings.Contains(text, "IMAGE_BINARY_NOISE") {
		t.Fatalf("raw stream noise leaked into extracted text: %q", text)
	}
}

func TestExtractPDFDecompressionLimit(t *testing.T) {
	old := MaxPDFStreamBytes
	MaxPDFStreamBytes = 64
	defer func() { MaxPDFStreamBytes = old }()

	big := zlibCompress(t, "BT ("+strings.Repeat("A", 200)+") Tj ET")
	var pdf bytes.Buffer
	pdf.WriteString("%PDF-1.4\n")
	fmt.Fprintf(&pdf, "1 0 obj << /Filter /FlateDecode /Length %d >>\nstream\n", len(big))
	pdf.Write(big)
	pdf.WriteString("\nendstream\nendobj\n")

	if _, _, err := ExtractText("bomb.pdf", pdf.Bytes()); !errors.Is(err, ErrInvalidUpload) {
		t.Fatalf("expected ErrInvalidUpload, got %v", err)
	}
}
