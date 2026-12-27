package charset

// Measures DecodeToUTF8 on files without a declared charset. The files are made
// from the strings in web/src/locales, encoded the way Windows and Unix
// programs save them.
//
//	go test ./internal/parser/charset -run TestMeasureUndeclared -v -count=1
//
// MEASURE_OUT=<file> writes one line per file, so diff can compare revisions.

import (
	"bufio"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"

	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/japanese"
	"golang.org/x/text/encoding/korean"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/traditionalchinese"
)

var tsString = regexp.MustCompile(`'((?:[^'\\\n]|\\.)*)'|"((?:[^"\\\n]|\\.)*)"`)

// localeStrings returns the distinct non-ASCII strings of one locale file.
func localeStrings(t *testing.T, locale string) []string {
	raw, err := os.ReadFile("../../../web/src/locales/" + locale + ".ts")
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	seen := map[string]bool{}
	for _, m := range tsString.FindAllStringSubmatch(string(raw), -1) {
		s := strings.TrimSpace(strings.NewReplacer(`\n`, " ", `\'`, "'", `\"`, `"`).Replace(m[1] + m[2]))
		if strings.ContainsFunc(s, func(r rune) bool { return r >= utf8.RuneSelf }) && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

func TestMeasureUndeclared(t *testing.T) {
	out := bufio.NewWriter(io.Discard)
	if name := os.Getenv("MEASURE_OUT"); name != "" {
		f, err := os.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		out.Reset(f)
		defer out.Flush()
	}

	shapes := []struct {
		name  string
		files int
		build func(pick func() string) string
	}{
		{"1 string", 300, func(pick func() string) string { return pick() }},
		{"csv, 1 row", 300, func(pick func() string) string { return csv(1, pick) }},
		{"csv, 5 rows", 200, func(pick func() string) string { return csv(5, pick) }},
		{"csv, 40 rows", 100, func(pick func() string) string { return csv(40, pick) }},
		{"12 lines", 100, func(pick func() string) string {
			lines := make([]string, 12)
			for i := range lines {
				lines[i] = pick()
			}
			return strings.Join(lines, "\n")
		}},
		{"csv, 1 value x40", 300, func(pick func() string) string {
			value := pick()
			return csv(40, func() string { return value })
		}},
		{"csv, 3 values x40", 300, func(pick func() string) string {
			values := []string{pick(), pick(), pick()}
			return csv(40, func() string { v := values[0]; values = append(values[1:], v); return v })
		}},
	}
	fmt.Printf("%-28s", "files that decode exactly")
	for _, s := range shapes {
		fmt.Printf(" | %-17s", s.name)
	}
	fmt.Println()

	total, exact, random := 0, 0, 0
	for _, c := range []struct {
		locale, charset string
		enc             encoding.Encoding
	}{
		{"ru", "windows-1251", charmap.Windows1251}, {"ru", "koi8-r", charmap.KOI8R},
		{"bg", "windows-1251", charmap.Windows1251}, {"ar", "windows-1256", charmap.Windows1256},
		{"zh", "gbk", simplifiedchinese.GBK}, {"zh-traditional", "gbk", simplifiedchinese.GBK},
		{"zh-traditional", "big5", traditionalchinese.Big5},
		{"ja", "shift_jis", japanese.ShiftJIS}, {"ja", "euc-jp", japanese.EUCJP}, {"ko", "euc-kr", korean.EUCKR},
		{"de", "windows-1252", charmap.Windows1252}, {"fr", "windows-1252", charmap.Windows1252},
		{"es", "windows-1252", charmap.Windows1252}, {"it", "windows-1252", charmap.Windows1252},
		{"pt-br", "windows-1252", charmap.Windows1252}, {"sv", "windows-1252", charmap.Windows1252},
		{"tr", "windows-1254", charmap.Windows1254},
	} {
		all := localeStrings(t, c.locale)
		rnd := rand.New(rand.NewPCG(1, 2))
		pick := func() string { return all[rnd.IntN(len(all))] }
		fmt.Printf("%-28s", c.locale+" "+c.charset)
		for _, s := range shapes {
			files, ok := 0, 0
			for i := range s.files {
				want, data := encode(c.enc, s.build(pick))
				if utf8.Valid(data) {
					continue
				}
				files++
				state := decodeState(data, want)
				if state == "exact" {
					ok++
				}
				if state == "random" {
					random++
				}
				fmt.Fprintf(out, "%s %s, %s, #%d: %s\n", c.locale, c.charset, s.name, i, state)
			}
			total += files
			exact += ok
			fmt.Printf(" | %4d of %-4d %4d%%", ok, files, 100*ok/max(files, 1))
		}
		fmt.Println()
	}
	fmt.Printf("total %d files, %d exact, %d differ from run to run\n", total, exact, random)
}

func csv(rows int, pick func() string) string {
	var sb strings.Builder
	sb.WriteString("id,value,qty\r\n")
	for i := range rows {
		fmt.Fprintf(&sb, "%d,%s,%d\r\n", i+1, strings.ReplaceAll(pick(), ",", " "), 7*i+1)
	}
	return sb.String()
}

// encode drops the characters the charset does not have.
func encode(enc encoding.Encoding, text string) (string, []byte) {
	var kept strings.Builder
	var data []byte
	for _, r := range text {
		if b, err := enc.NewEncoder().Bytes([]byte(string(r))); err == nil {
			kept.WriteRune(r)
			data = append(data, b...)
		}
	}
	return kept.String(), data
}

// decodeState decodes data several times: chardet returns equal scores in
// random order, so one file can decode differently from run to run.
func decodeState(data []byte, want string) string {
	first, _ := DecodeToUTF8(data, "text/csv")
	for range 9 {
		if again, _ := DecodeToUTF8(data, "text/csv"); string(again) != string(first) {
			return "random"
		}
	}
	if string(first) == want {
		return "exact"
	}
	return "wrong"
}
