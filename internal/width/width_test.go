package width

import (
	"bufio"
	"encoding/hex"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/dsnet/try"
)

func TestCharMatchesFixtures(t *testing.T) {
	defer try.F(t.Fatal)
	file := try.E1(os.Open("testdata/chars.txt"))
	defer file.Close()
	type entry struct {
		start rune
		width int
	}
	var entries []entry
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		start, _ := strconv.ParseInt(fields[0], 16, 32)
		w, _ := strconv.Atoi(fields[1])
		entries = append(entries, entry{rune(start), w})
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	for i, e := range entries {
		end := rune(0x110000)
		if i+1 < len(entries) {
			end = entries[i+1].start
		}
		for c := e.start; c < end; c++ {
			if c >= 0xD800 && c <= 0xDFFF {
				continue
			}
			w, ok := Char(c)
			if !ok {
				w = -1
			}
			if w != e.width {
				t.Fatalf("U+%04X: got %d, want %d", c, w, e.width)
			}
		}
	}
}

func TestStringMatchesFixtures(t *testing.T) {
	defer try.F(t.Fatal)
	file := try.E1(os.Open("testdata/strings.txt"))
	defer file.Close()
	scanner := bufio.NewScanner(file)
	count := 0
	for scanner.Scan() {
		line := scanner.Text()
		at := strings.LastIndexByte(line, ' ')
		bytes, _ := hex.DecodeString(line[:at])
		want, _ := strconv.Atoi(line[at+1:])
		if got := String(string(bytes)); got != want {
			t.Fatalf("%q: got %d, want %d", bytes, got, want)
		}
		count++
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	if count != 30000 {
		t.Fatalf("read %d cases", count)
	}
}

func TestStringBasics(t *testing.T) {
	for text, want := range map[string]int{"": 0, "abc": 3, "漢字": 4, "a\r\nb": 3, "▰▱": 2, "\x1b": 1} {
		if got := String(text); got != want {
			t.Errorf("%q: got %d, want %d", text, got, want)
		}
	}
}
