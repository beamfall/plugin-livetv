package xmltv

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"unicode/utf8"
)

// encoding/xml materializes a complete character-data, comment or CDATA token
// before returning it. A remote guide can otherwise turn one very long field
// into an allocation as large as the decoded document even when the receiver
// retains only a short prefix. chunkXMLReader inserts semantically inert token
// boundaries into long raw runs before encoding/xml sees them.
//
// XML markup is copied verbatim. Oversized tags, declarations and processing
// instructions fail closed because they cannot be split without changing XML
// semantics. The normal XML decoder remains responsible for all syntax and
// entity validation.
const (
	xmlTokenChunkBytes = maxFieldBytes
	maxXMLMarkupBytes  = 64 << 10
	maxXMLEntityBytes  = 1024
)

var errXMLMarkupTooLarge = errors.New("xmltv: XML markup exceeds its byte limit")

type xmlReadMode uint8

const (
	xmlText xmlReadMode = iota
	xmlMarkupStart
	xmlTag
	xmlDirective
	xmlProcessingInstruction
	xmlComment
	xmlCDATA
)

type chunkXMLReader struct {
	in  *bufio.Reader
	out bytes.Buffer
	err error

	mode         xmlReadMode
	count        int
	quote        byte
	bracketDepth int
	previous     byte
}

func newChunkXMLReader(r io.Reader) io.Reader {
	return &chunkXMLReader{in: bufio.NewReaderSize(r, xmlTokenChunkBytes+maxXMLEntityBytes+8)}
}

func (r *chunkXMLReader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	for r.out.Len() < len(p) && r.err == nil {
		if err := r.step(); err != nil {
			r.err = err
		}
	}
	if r.out.Len() > 0 {
		return r.out.Read(p)
	}
	return 0, r.err
}

func (r *chunkXMLReader) step() error {
	switch r.mode {
	case xmlText:
		return r.stepText()
	case xmlMarkupStart:
		return r.stepMarkupStart()
	case xmlTag:
		return r.stepTag(false)
	case xmlDirective:
		return r.stepTag(true)
	case xmlProcessingInstruction:
		return r.stepProcessingInstruction()
	case xmlComment:
		return r.stepComment()
	case xmlCDATA:
		return r.stepCDATA()
	default:
		return errors.New("xmltv: invalid XML reader state")
	}
}

func (r *chunkXMLReader) stepText() error {
	peekSize := xmlTokenChunkBytes + maxXMLEntityBytes + 8
	data, peekErr := r.in.Peek(peekSize)
	if len(data) == 0 {
		return peekErr
	}
	if markup := bytes.IndexByte(data, '<'); markup >= 0 && markup <= xmlTokenChunkBytes {
		r.out.Write(data[:markup+1])
		_, _ = r.in.Discard(markup + 1)
		r.mode, r.count, r.previous = xmlMarkupStart, 0, 0
		return nil
	}
	if len(data) <= xmlTokenChunkBytes {
		r.out.Write(data)
		_, _ = r.in.Discard(len(data))
		return nil
	}
	cut, err := safeTextCut(data, xmlTokenChunkBytes)
	if err != nil {
		return err
	}
	r.out.Write(data[:cut])
	r.out.WriteString("<!---->")
	_, _ = r.in.Discard(cut)
	return nil
}

// safeTextCut moves a proposed raw-text boundary away from UTF-8 runes, XML
// entity references and the forbidden character-data sequence ]]>. Latin-1
// input is also accepted: a run of more than three continuation-looking bytes
// cannot be one UTF-8 rune, so the original byte boundary remains safe before
// the XML decoder's CharsetReader expands it.
func safeTextCut(data []byte, proposed int) (int, error) {
	cut := proposed
	original := cut
	for moved := 0; cut < len(data) && isUTF8Continuation(data[cut]) && moved < 3; moved++ {
		cut--
	}
	if cut < len(data) && isUTF8Continuation(data[cut]) {
		cut = original
	}
	start := max(cut-2, 0)
	end := min(cut+2, len(data)-3)
	for i := start; i <= end; i++ {
		if bytes.Equal(data[i:i+3], []byte("]]>")) && i < cut && i+3 > cut {
			cut = i
			break
		}
	}
	lastAmp := bytes.LastIndexByte(data[:cut], '&')
	lastSemi := bytes.LastIndexByte(data[:cut], ';')
	if lastAmp > lastSemi {
		semi := bytes.IndexByte(data[cut:], ';')
		if semi < 0 || cut+semi+1-lastAmp > maxXMLEntityBytes {
			return 0, errXMLMarkupTooLarge
		}
		cut += semi + 1
	}
	return cut, nil
}

func (r *chunkXMLReader) stepMarkupStart() error {
	if prefix, _ := r.in.Peek(8); len(prefix) >= 8 && bytes.Equal(prefix[:8], []byte("![CDATA[")) {
		return r.consumePrefix(8, xmlCDATA)
	}
	if prefix, _ := r.in.Peek(3); len(prefix) >= 3 && bytes.Equal(prefix[:3], []byte("!--")) {
		return r.consumePrefix(3, xmlComment)
	}
	prefix, err := r.in.Peek(1)
	if len(prefix) == 0 {
		return err
	}
	switch prefix[0] {
	case '?':
		return r.consumePrefix(1, xmlProcessingInstruction)
	case '!':
		return r.consumePrefix(1, xmlDirective)
	default:
		r.mode = xmlTag
		return nil
	}
}

func (r *chunkXMLReader) consumePrefix(size int, mode xmlReadMode) error {
	for range size {
		b, err := r.in.ReadByte()
		if err != nil {
			return err
		}
		r.out.WriteByte(b)
	}
	r.mode, r.count, r.previous = mode, 0, 0
	return nil
}

func (r *chunkXMLReader) stepTag(directive bool) error {
	b, err := r.in.ReadByte()
	if err != nil {
		return err
	}
	r.out.WriteByte(b)
	r.count++
	if r.count > maxXMLMarkupBytes {
		return errXMLMarkupTooLarge
	}
	if r.quote != 0 {
		if b == r.quote {
			r.quote = 0
		}
		return nil
	}
	if b == '\'' || b == '"' {
		r.quote = b
		return nil
	}
	if directive {
		switch b {
		case '[':
			r.bracketDepth++
		case ']':
			if r.bracketDepth > 0 {
				r.bracketDepth--
			}
		}
	}
	if b == '>' && r.bracketDepth == 0 {
		r.mode, r.count = xmlText, 0
	}
	return nil
}

func (r *chunkXMLReader) stepProcessingInstruction() error {
	if prefix, _ := r.in.Peek(2); len(prefix) == 2 && bytes.Equal(prefix, []byte("?>")) {
		return r.consumeEnd(2)
	}
	return r.copyMarkupByte()
}

func (r *chunkXMLReader) stepComment() error {
	if r.count >= xmlTokenChunkBytes && r.previous != '-' {
		r.out.WriteString("--><!--")
		r.count, r.previous = 0, 0
		return nil
	}
	remaining := xmlTokenChunkBytes - r.count
	if remaining <= 0 {
		remaining = 1
	}
	data, peekErr := r.in.Peek(remaining + 3)
	if len(data) == 0 {
		return peekErr
	}
	if end := bytes.Index(data, []byte("-->")); end >= 0 && end < remaining {
		r.out.Write(data[:end])
		_, _ = r.in.Discard(end)
		r.count += end
		if end > 0 {
			r.previous = data[end-1]
		}
		return r.consumeEnd(3)
	}
	cut := nonzeroRuneCut(data, min(remaining, len(data)))
	if cut == remaining && cut > 0 && data[cut-1] == '-' {
		cut--
	}
	if cut == 0 {
		cut = nonzeroRuneCut(data, min(remaining+1, len(data)))
	}
	r.out.Write(data[:cut])
	_, _ = r.in.Discard(cut)
	r.count += cut
	r.previous = data[cut-1]
	return nil
}

func (r *chunkXMLReader) stepCDATA() error {
	if r.count >= xmlTokenChunkBytes {
		r.out.WriteString("]]><!----><![CDATA[")
		r.count, r.previous = 0, 0
		return nil
	}
	remaining := xmlTokenChunkBytes - r.count
	data, peekErr := r.in.Peek(remaining + 3)
	if len(data) == 0 {
		return peekErr
	}
	if end := bytes.Index(data, []byte("]]>")); end >= 0 && end < remaining {
		r.out.Write(data[:end])
		_, _ = r.in.Discard(end)
		r.count += end
		if end > 0 {
			r.previous = data[end-1]
		}
		return r.consumeEnd(3)
	}
	cut := nonzeroRuneCut(data, min(remaining, len(data)))
	r.out.Write(data[:cut])
	_, _ = r.in.Discard(cut)
	r.count += cut
	r.previous = data[cut-1]
	return nil
}

func safeRuneCut(data []byte, proposed int) int {
	cut := proposed
	original := cut
	for moved := 0; cut < len(data) && isUTF8Continuation(data[cut]) && moved < 3; moved++ {
		cut--
	}
	if cut < len(data) && isUTF8Continuation(data[cut]) {
		return original
	}
	return cut
}

func nonzeroRuneCut(data []byte, proposed int) int {
	if cut := safeRuneCut(data, proposed); cut > 0 {
		return cut
	}
	_, size := utf8.DecodeRune(data)
	return min(size, len(data))
}

func (r *chunkXMLReader) copyMarkupByte() error {
	b, err := r.in.ReadByte()
	if err != nil {
		return err
	}
	r.out.WriteByte(b)
	r.count++
	if r.count > maxXMLMarkupBytes {
		return errXMLMarkupTooLarge
	}
	return nil
}

func (r *chunkXMLReader) consumeEnd(size int) error {
	for range size {
		b, err := r.in.ReadByte()
		if err != nil {
			return err
		}
		r.out.WriteByte(b)
	}
	r.mode, r.count, r.previous = xmlText, 0, 0
	return nil
}

func isUTF8Continuation(b byte) bool {
	return b&0xc0 == 0x80
}
