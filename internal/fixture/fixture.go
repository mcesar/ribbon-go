// Package fixture reads the test cases that the Rust ribbon answered: one JSON object per
// line, gzipped when the file name ends in .gz.
package fixture

import (
	"bufio"
	"compress/gzip"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"io"
	"os"
	"strings"
	"testing"
)

// Case is one case: its fields as raw JSON.
type Case map[string]jsontext.Value

// Read reads the cases in a file.
func Read(t testing.TB, path string) []Case {
	t.Helper()
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	var reader io.Reader = file
	if strings.HasSuffix(path, ".gz") {
		if reader, err = gzip.NewReader(file); err != nil {
			t.Fatal(err)
		}
	}
	var cases []Case
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(nil, 1<<26)
	for scanner.Scan() {
		var c Case
		if err := json.Unmarshal(scanner.Bytes(), &c); err != nil {
			t.Fatal(err)
		}
		cases = append(cases, c)
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	if len(cases) == 0 {
		t.Fatal("no cases")
	}
	return cases
}

// Field decodes one field of a case; a missing field is the zero value.
func Field[T any](t testing.TB, c Case, name string) T {
	t.Helper()
	var v T
	if c[name] == nil {
		return v
	}
	if err := json.Unmarshal(c[name], &v); err != nil {
		t.Fatalf("field %s: %v", name, err)
	}
	return v
}

// Equal is true when two JSON texts hold the same value, whatever the order of object keys
// and the spelling of numbers.
func Equal(a, b []byte) bool {
	x, y := jsontext.Value(append([]byte{}, a...)), jsontext.Value(append([]byte{}, b...))
	if x.Canonicalize() != nil || y.Canonicalize() != nil {
		return string(a) == string(b)
	}
	return string(x) == string(y)
}

// Same is Equal for a Go value and a JSON text.
func Same[T any](got T, want []byte) bool {
	data, err := json.Marshal(got)
	return err == nil && Equal(data, want)
}
