//
//  Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
//
//  Licensed under the Apache License, Version 2.0 (the "License");
//  you may not use this file except in compliance with the License.
//  You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
//  Unless required by applicable law or agreed to in writing, software
//  distributed under the License is distributed on an "AS IS" BASIS,
//  WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
//  See the License for the specific language governing permissions and
//  limitations under the License.
//

package charset

// Shared charset-label resolution and decode-acceptance helpers. Both
// email_parser.go (RFC 2047 headers, mail bodies) and html_parser.go
// (decodeHTMLToUTF8) build on these, so a label resolves to the same
// decoder everywhere and the "first candidate that decodes without
// replacement runes" walk exists exactly once.

import (
	"bytes"
	"cmp"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/saintfish/chardet"
	htmlcharset "golang.org/x/net/html/charset"
	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/japanese"
	"golang.org/x/text/encoding/korean"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/traditionalchinese"
	"golang.org/x/text/transform"
)

// canonicalCharsetLabel canonicalizes a charset label for comparison and
// lookup: ASCII lower-casing with surrounding whitespace plus '-' and '_'
// removed, so detector outputs and WHATWG spellings such as "GB-18030",
// "Shift_JIS" or "EUC-KR" fold onto one canonical form.
func canonicalCharsetLabel(label string) string {
	return strings.NewReplacer("-", "", "_", "").Replace(strings.ToLower(strings.TrimSpace(label)))
}

// CharsetEncoding maps a charset label to its decoder, covering the
// charsets common in real-world mail and legacy HTML beyond utf-8: the
// Chinese families (gb2312/gbk/gb18030, big5), shift_jis, euc-kr, and
// latin-1. It is the single label resolver shared by the RFC 2047 header
// decoder, decodeMailPayload (mail bodies), and decodeHTMLToUTF8 (HTML
// bytes) so every caller resolves a charset label identically.
//
// The "gb2312" label maps to GBK, not HZGB2312: mail labeled gb2312 carries
// plain 8-bit GB2312 bytes, while HZGB2312 only decodes the 7-bit HZ escape
// form used under the distinct "hz-gb-2312" label.
//
// Korean code page 949 (Unified Hangul Code) is labeled "cp949", "ms949",
// "uhc" or "x-windows-949" by Python, Java and many Korean mail systems.
// None of these is a WHATWG label, so htmlcharset.Lookup does not know them;
// they map to korean.EUCKR, which decodes the full code page 949 (EUC-KR plus
// the 8,822 extra Hangul syllables such as "똠" and "뷁").
func CharsetEncoding(charset string) (encoding.Encoding, bool) {
	switch canonicalCharsetLabel(charset) {
	case "gb2312", "gbk":
		return simplifiedchinese.GBK, true
	case "gb18030":
		return simplifiedchinese.GB18030, true
	case "hzgb2312":
		return simplifiedchinese.HZGB2312, true
	case "big5":
		return traditionalchinese.Big5, true
	case "shiftjis", "sjis":
		return japanese.ShiftJIS, true
	case "euckr", "cp949", "ms949", "uhc", "xwindows949":
		return korean.EUCKR, true
	case "iso88591", "latin1":
		return charmap.ISO8859_1, true
	}
	return nil, false
}

// decodeWithCharset decodes payload under one charset label, rejecting the
// result when it produces replacement runes (U+FFFD). An empty label is
// treated as utf-8.
func decodeWithCharset(payload []byte, charset string) (string, error) {
	switch canonicalCharsetLabel(charset) {
	case "utf8", "":
		s := string(payload)
		if !strings.ContainsRune(s, '\ufffd') {
			return s, nil
		}
		return "", fmt.Errorf("invalid utf-8")
	}
	if enc, ok := CharsetEncoding(charset); ok {
		return decodeTransform(payload, enc.NewDecoder())
	}
	if enc, _ := htmlcharset.Lookup(charset); enc != nil {
		return decodeTransform(payload, enc.NewDecoder())
	}
	return "", fmt.Errorf("unsupported charset: %s", charset)
}

// isRecognizedCharset reports whether charset maps to a known decoder
// either via our shared CharsetEncoding resolver or htmlcharset.Lookup.
func isRecognizedCharset(charset string) bool {
	switch canonicalCharsetLabel(charset) {
	case "utf8", "":
		return true
	}
	if _, ok := CharsetEncoding(charset); ok {
		return true
	}
	if enc, _ := htmlcharset.Lookup(charset); enc != nil {
		return true
	}
	return false
}

// decodeTransform decodes payload through decoder, rejecting results that
// contain replacement runes.
func decodeTransform(payload []byte, decoder *encoding.Decoder) (string, error) {
	reader := transform.NewReader(bytes.NewReader(payload), decoder)
	decoded, err := io.ReadAll(reader)
	if err != nil {
		return "", err
	}
	if !strings.ContainsRune(string(decoded), '\ufffd') {
		return string(decoded), nil
	}
	return "", fmt.Errorf("decode produced replacement characters")
}

// decodeFirstCharsetMatch walks the candidate labels in order and returns
// the first decode that succeeds without replacement runes, along with the
// label that produced it. It is the shared fallback-chain walker behind
// both decodeMailPayload and decodeHTMLToUTF8.
func decodeFirstCharsetMatch(data []byte, labels []string) (string, string, bool) {
	for _, label := range labels {
		if decoded, err := decodeWithCharset(data, label); err == nil {
			return decoded, label, true
		}
	}
	return "", "", false
}

// cjkCharsetLabels is the ordered brute-force decode loop for bytes that are
// neither valid UTF-8 nor carrying a BOM / explicit charset declaration.
// GB18030 (the GBK superset) leads for CJK documents, followed by Big5,
// Shift-JIS and EUC-KR.
var cjkCharsetLabels = []string{"gb18030", "big5", "shift_jis", "euc-kr"}

const (
	// charsetSampleSize bounds the bytes statistical detection reads.
	charsetSampleSize = 1024

	// charsetDetectConfidence is the minimum statistical-detection confidence
	// (on chardet's 0-100 scale) allowed to override the CJK decode loop.
	charsetDetectConfidence = 90

	// cjkFlatConfidence is what chardet gives a CJK charset that decodes the
	// bytes without producing any of its common characters.
	cjkFlatConfidence = 10

	// cjkUndecidedBytes is the number of non-ASCII bytes up to which real CJK
	// text can stay at cjkFlatConfidence.
	cjkUndecidedBytes = 80
)

// windowsCharsets maps the ISO charsets chardet reports to the Windows code
// pages that also assign letters and punctuation to bytes 0x80-0x9F.
var windowsCharsets = map[string]string{
	"iso88591": "windows-1252",
	"iso88597": "windows-1253",
	"iso88598": "windows-1255",
	"iso88599": "windows-1254",
}

type detectedCharset struct {
	label      string
	confidence int
}

// detectCharsets ranks the charsets chardet considers possible for data, best
// first. The sample starts at the first non-ASCII byte: the ASCII before it
// says nothing about the charset and can fill the whole sample.
func detectCharsets(data []byte) []detectedCharset {
	sample := data[max(slices.IndexFunc(data, isNonASCII), 0):]
	if len(sample) > charsetSampleSize {
		sample = sample[:charsetSampleSize]
	}
	results, err := chardet.NewTextDetector().DetectAll(sample)
	if err != nil {
		return nil
	}
	hasC1 := slices.ContainsFunc(data, func(b byte) bool { return b >= 0x80 && b <= 0x9f })
	var ranked []detectedCharset
	for _, r := range results {
		label := strings.ToLower(r.Charset)
		if label == "gb-18030" {
			label = "gb18030"
		}
		if windows, ok := windowsCharsets[canonicalCharsetLabel(label)]; ok && hasC1 {
			label = windows
		}
		if isRecognizedCharset(label) {
			ranked = append(ranked, detectedCharset{label, r.Confidence})
		}
	}
	// chardet returns equal scores in random order. Reverse label order makes
	// the result repeatable and puts the Windows code pages first.
	slices.SortFunc(ranked, func(a, b detectedCharset) int {
		return cmp.Or(cmp.Compare(b.confidence, a.confidence), strings.Compare(b.label, a.label))
	})
	return ranked
}

// isSingleByteCharset reports whether label names one of the single-byte
// charsets chardet knows, as opposed to a CJK or Unicode one.
func isSingleByteCharset(label string) bool {
	return strings.HasPrefix(label, "windows-") || strings.HasPrefix(label, "iso-8859-") || strings.HasPrefix(label, "koi8-")
}

func isNonASCII(b byte) bool { return b >= utf8.RuneSelf }

// mayBeCJK reports whether undeclared data can be CJK text. A CJK decoder
// accepting the bytes is no proof: GB18030 reads the "ür" of a Latin-1 "für"
// as one Chinese character, and Shift-JIS reads lowercase KOI8-R as katakana.
func mayBeCJK(data []byte, ranked []detectedCharset) bool {
	nonASCII, accented := 0, 0
	for i, b := range data {
		if !isNonASCII(b) {
			continue
		}
		nonASCII++
		if b >= 0xc0 && (i == 0 || !isNonASCII(data[i-1])) && (i+1 == len(data) || !isNonASCII(data[i+1])) {
			accented++
		}
	}
	// Accented Latin letters are bytes from 0xC0 up and mostly stand between
	// ASCII ones. CJK characters put non-ASCII bytes side by side, except for
	// some Big5 and Shift-JIS ones, which mostly have lower lead bytes.
	if accented*2 > nonASCII {
		return false
	}
	return len(ranked) == 0 || slices.ContainsFunc(ranked, func(r detectedCharset) bool {
		return !isSingleByteCharset(r.label) && (r.confidence > cjkFlatConfidence || nonASCII <= cjkUndecidedBytes)
	})
}

var (
	htmlMetaCharsetRe = regexp.MustCompile(`(?i)<meta[^>]*charset\s*=\s*["']?\s*([a-z0-9._+\-]+)`)
	// An XML declaration exists only at the start of a document (XML 1.0
	// §2.8); one quoted later, e.g. in a code sample, declares nothing.
	xmlEncodingRe = regexp.MustCompile(`(?i)\A[ \t\r\n]*<\?xml[^>]*encoding\s*=\s*["']?\s*([a-z0-9._+\-]+)`)
)

func declaresWindows1252(data []byte) bool {
	if len(data) > 1024 {
		data = data[:1024]
	}
	for _, m := range htmlMetaCharsetRe.FindAllSubmatch(data, -1) {
		if _, name := htmlcharset.Lookup(string(m[1])); name == "windows-1252" {
			return true
		}
	}
	for _, m := range xmlEncodingRe.FindAllSubmatch(data, -1) {
		if _, name := htmlcharset.Lookup(string(m[1])); name == "windows-1252" {
			return true
		}
	}
	return false
}

func declaredXMLEncoding(data []byte) string {
	sample := data
	if len(sample) > 1024 {
		sample = sample[:1024]
	}
	m := xmlEncodingRe.FindSubmatch(sample)
	if len(m) > 1 {
		return string(m[1])
	}
	return ""
}

// extractCharsetHint extracts any explicit charset label from hint,
// whether hint is a bare charset ("gb2312") or a media type parameter ("text/plain; charset=gb2312").
func extractCharsetHint(hint string) string {
	hint = strings.TrimSpace(hint)
	if hint == "" {
		return ""
	}
	if !strings.Contains(hint, "/") {
		return hint
	}
	if idx := strings.Index(strings.ToLower(hint), "charset="); idx != -1 {
		cs := hint[idx+len("charset="):]
		cs = strings.Trim(cs, `"' `)
		if end := strings.IndexAny(cs, "; \t\r\n"); end != -1 {
			cs = cs[:end]
		}
		return cs
	}
	return ""
}

// utf8BOM is the byte-order mark as it appears once the payload is UTF-8.
var utf8BOM = []byte("\ufeff")

// DecodeToUTF8 converts arbitrary data bytes into UTF-8.
// If data is already valid UTF-8, it returns data untouched with encoding "utf-8".
// A leading byte-order mark is dropped on every path so it never leaks into
// the first heading, CSV header, or JSON token.
// hint can be:
//   - An explicit charset label (e.g. "gbk", "gb2312", "big5", from MIME headers)
//   - A MIME Content-Type (e.g. "text/html", "application/xhtml+xml", "text/csv", "text/plain")
//   - Empty string ""
//
// It returns the decoded UTF-8 bytes and the canonical encoding label used.
func DecodeToUTF8(data []byte, hint string) ([]byte, string) {
	decoded, label := decodeToUTF8(data, hint)
	return bytes.TrimPrefix(decoded, utf8BOM), label
}

func decodeToUTF8(data []byte, hint string) ([]byte, string) {
	if len(data) == 0 {
		return data, "utf-8"
	}

	// 1. Explicit charset declaration from hint (e.g. email MIME headers).
	// If the caller explicitly declared a non-UTF8 charset, prioritize trying it first.
	// This correctly handles 7-bit ASCII escape encodings like HZ-GB-2312, where bytes are
	// valid ASCII (thus valid UTF-8) but represent encoded Chinese escape sequences.
	// We verify the charset is recognized so unrecognized labels (e.g. "unknown-8bit")
	// do not corrupt UTF-8 text or bypass validation.
	if cs := extractCharsetHint(hint); cs != "" && canonicalCharsetLabel(cs) != "utf8" && isRecognizedCharset(cs) {
		if decoded, err := decodeWithCharset(data, cs); err == nil {
			return []byte(decoded), canonicalCharsetLabel(cs)
		}
	}

	// 2. BOM prescan (Byte Order Mark).
	// RFC 7303 §3.2 and XML specs define BOM as the authoritative physical encoding signature
	// that overrides conflicting in-band text declarations (e.g. UTF-8 BOM with <?xml encoding="ISO-8859-1"?>).
	// When contentType is "", DetermineEncoding reports certain=true strictly when a physical BOM is present.
	if enc, name, certain := htmlcharset.DetermineEncoding(data, ""); certain && enc != nil {
		if decoded, err := decodeTransform(data, enc.NewDecoder()); err == nil {
			return []byte(decoded), name
		}
	}

	// 3. XML declaration check (e.g. <?xml version="1.0" encoding="GB2312"?> in EPUB XHTML).
	// Evaluated before the UTF-8 fast-path so that 7-bit ASCII-compatible escape encodings
	// like HZ-GB-2312 declared in XML are decoded rather than treated as valid ASCII UTF-8.
	if xmlEnc := declaredXMLEncoding(data); xmlEnc != "" && canonicalCharsetLabel(xmlEnc) != "utf8" && isRecognizedCharset(xmlEnc) {
		if decoded, err := decodeWithCharset(data, xmlEnc); err == nil {
			return []byte(decoded), canonicalCharsetLabel(xmlEnc)
		}
	}

	// 4. Fast-path: already valid UTF-8.
	if utf8.Valid(data) {
		return data, "utf-8"
	}

	// 5. Document prescan via DetermineEncoding (handles HTML meta charset, and Content-Type)
	contentType := ""
	if strings.Contains(hint, "/") {
		contentType = hint
	}
	if enc, name, _ := htmlcharset.DetermineEncoding(data, contentType); enc != nil &&
		(name != "windows-1252" || declaresWindows1252(data)) {
		if decoded, err := decodeTransform(data, enc.NewDecoder()); err == nil {
			return []byte(decoded), name
		}
	}

	// 6. Statistical detection with chardet (confidence >= 90)
	ranked := detectCharsets(data)
	if len(ranked) > 0 && ranked[0].confidence >= charsetDetectConfidence {
		if decoded, err := decodeWithCharset(data, ranked[0].label); err == nil {
			return []byte(decoded), ranked[0].label
		}
	}

	// 7. CJK decode loop: gb18030 -> big5 -> shift_jis -> euc-kr
	if mayBeCJK(data, ranked) {
		if decoded, label, ok := decodeFirstCharsetMatch(data, cjkCharsetLabels); ok {
			return []byte(decoded), label
		}
	}

	// 8. Single-byte text: the best-ranked charset, then ISO-8859-1.
	for _, r := range ranked {
		if isSingleByteCharset(r.label) {
			if decoded, err := decodeWithCharset(data, r.label); err == nil {
				return []byte(decoded), r.label
			}
		}
	}
	if decoded, err := decodeWithCharset(data, "iso-8859-1"); err == nil {
		return []byte(decoded), "iso-8859-1"
	}

	// Defensive fallback: unreachable for non-empty input as terminal ISO-8859-1
	// accepts every byte sequence without producing replacement runes.
	return data, ""
}
