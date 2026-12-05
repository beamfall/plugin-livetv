package xmltv

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"
)

func testChunkReader(input string, mode xmlReadMode) *chunkXMLReader {
	return &chunkXMLReader{
		in:   bufio.NewReaderSize(strings.NewReader(input), xmlTokenChunkBytes+maxXMLEntityBytes+8),
		mode: mode,
	}
}

func TestChunkXMLReaderDefensivePaths(t *testing.T) {
	r := testChunkReader("", xmlText)
	if n, err := r.Read(nil); n != 0 || err != nil {
		t.Fatalf("empty Read = %d, %v", n, err)
	}
	r.mode = xmlReadMode(255)
	if err := r.step(); err == nil {
		t.Fatal("invalid reader mode succeeded")
	}

	for name, run := range map[string]func() error{
		"markup start eof": func() error { return testChunkReader("", xmlMarkupStart).stepMarkupStart() },
		"prefix eof":       func() error { return testChunkReader("x", xmlText).consumePrefix(2, xmlTag) },
		"tag eof":          func() error { return testChunkReader("", xmlTag).stepTag(false) },
		"comment eof":      func() error { return testChunkReader("", xmlComment).stepComment() },
		"cdata eof":        func() error { return testChunkReader("", xmlCDATA).stepCDATA() },
		"markup byte eof":  func() error { return testChunkReader("", xmlTag).copyMarkupByte() },
		"end eof":          func() error { return testChunkReader("x", xmlTag).consumeEnd(2) },
	} {
		t.Run(name, func(t *testing.T) {
			if err := run(); !errors.Is(err, io.EOF) {
				t.Fatalf("error = %v, want EOF", err)
			}
		})
	}

	comment := testChunkReader("-x", xmlComment)
	comment.count, comment.previous = xmlTokenChunkBytes, '-'
	if err := comment.stepComment(); err != nil || comment.count != xmlTokenChunkBytes+2 {
		t.Fatalf("comment boundary progress = count %d, err %v", comment.count, err)
	}
	comment = testChunkReader("-", xmlComment)
	comment.count = xmlTokenChunkBytes - 1
	if err := comment.stepComment(); err != nil || comment.count != xmlTokenChunkBytes {
		t.Fatalf("comment dash progress = count %d, err %v", comment.count, err)
	}
	comment = testChunkReader("x-->", xmlComment)
	if err := comment.stepComment(); err != nil || comment.mode != xmlText || comment.out.String() != "x-->" {
		t.Fatalf("comment close = output %q mode %d err %v", comment.out.String(), comment.mode, err)
	}

	cdata := testChunkReader("x]]>", xmlCDATA)
	if err := cdata.stepCDATA(); err != nil || cdata.mode != xmlText || cdata.out.String() != "x]]>" {
		t.Fatalf("CDATA close = output %q mode %d err %v", cdata.out.String(), cdata.mode, err)
	}
	cdata = testChunkReader("éx", xmlCDATA)
	cdata.count = xmlTokenChunkBytes - 1
	if err := cdata.stepCDATA(); err != nil || cdata.count != xmlTokenChunkBytes+1 || !bytes.Equal(cdata.out.Bytes(), []byte("é")) {
		t.Fatalf("CDATA rune progress = count %d, err %v", cdata.count, err)
	}

	markup := testChunkReader("x", xmlTag)
	markup.count = maxXMLMarkupBytes
	if err := markup.copyMarkupByte(); !errors.Is(err, errXMLMarkupTooLarge) {
		t.Fatalf("oversized processing instruction = %v", err)
	}
}

func TestSafeTextAndRuneCuts(t *testing.T) {
	continuations := []byte{'x', 0x80, 0x80, 0x80, 0x80, 'y'}
	if cut := safeRuneCut(continuations, 4); cut != 4 {
		t.Fatalf("Latin-1 continuation run cut = %d", cut)
	}
	if cut := safeRuneCut([]byte("xéy"), 2); cut != 1 {
		t.Fatalf("UTF-8 rune cut = %d", cut)
	}

	if cut, err := safeTextCut([]byte("xx]]>xx"), 4); err != nil || cut != 2 {
		t.Fatalf("forbidden sequence cut = %d, %v", cut, err)
	}
	if cut, err := safeTextCut([]byte("xéy"), 2); err != nil || cut != 1 {
		t.Fatalf("UTF-8 text cut = %d, %v", cut, err)
	}
	if cut, err := safeTextCut(continuations, 4); err != nil || cut != 4 {
		t.Fatalf("Latin-1 text cut = %d, %v", cut, err)
	}
	if cut, err := safeTextCut([]byte("abc&amp;def"), 5); err != nil || cut != 8 {
		t.Fatalf("entity cut = %d, %v", cut, err)
	}
	if _, err := safeTextCut([]byte("abc&"+strings.Repeat("x", maxXMLEntityBytes+2)), 4); !errors.Is(err, errXMLMarkupTooLarge) {
		t.Fatalf("unterminated entity error = %v", err)
	}
	if _, err := safeTextCut([]byte("&"+strings.Repeat("x", maxXMLEntityBytes)+";"), 1); !errors.Is(err, errXMLMarkupTooLarge) {
		t.Fatalf("oversized entity error = %v", err)
	}
	data := append(bytes.Repeat([]byte{'x'}, xmlTokenChunkBytes), '&')
	data = append(data, bytes.Repeat([]byte{'y'}, 2*xmlTokenChunkBytes)...)
	r := testChunkReader(string(data), xmlText)
	if err := r.stepText(); err != nil {
		t.Fatalf("first text chunk = %v", err)
	}
	if err := r.stepText(); !errors.Is(err, errXMLMarkupTooLarge) {
		t.Fatalf("stepText entity error = %v", err)
	}
}
