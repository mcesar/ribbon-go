package context

import (
	"reflect"
	"strings"
	"testing"
)

func lines(text string) []string {
	// Split on "\n", drop a trailing "\r", and no last empty line.
	var out []string
	for len(text) > 0 {
		line, rest, found := strings.Cut(text, "\n")
		out = append(out, strings.TrimSuffix(line, "\r"))
		if !found {
			break
		}
		text = rest
	}
	return out
}

func eq(t *testing.T, got, want []int) {
	t.Helper()
	if len(got) == 0 && len(want) == 0 {
		return
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestFindsClassMethodAndIf(t *testing.T) {
	code := lines("class Upload {\n  start() {\n    const a = 1\n    if (a) {\n      run()\n\n      done()\n    }\n  }\n}")
	eq(t, Enclosing(code, 6, 5), []int{0, 1, 3})
	eq(t, Enclosing(code, 6, 2), []int{1, 3})
	eq(t, Enclosing(code, 2, 5), []int{0, 1})
	eq(t, Enclosing(code, 0, 5), []int{})
}

func TestSkipsFinishedSiblings(t *testing.T) {
	code := lines("function f() {\n  if (a) {\n    x()\n  }\n  y()\n}")
	eq(t, Enclosing(code, 4, 5), []int{0})
}

func TestAMultiLineSignatureShowsItsFirstLine(t *testing.T) {
	code := lines("export function load(\n  id: string,\n): Promise<void> {\n  fetch(id)\n}")
	eq(t, Enclosing(code, 3, 5), []int{0})
}

func TestPythonAndYamlBlocksEndWithAColon(t *testing.T) {
	code := lines("class A:\n    def run(self):\n        return 1")
	eq(t, Enclosing(code, 2, 5), []int{0, 1})
	yaml := lines("jobs:\n  test:\n    steps:\n      - run: npm test")
	eq(t, Enclosing(yaml, 3, 5), []int{0, 1, 2})
}

func TestTellsDefinitionsFromOtherBlocks(t *testing.T) {
	for _, line := range []string{
		"export const BulkPriceListsUploadDialog = ({",
		"  const runUpload = async (upload: () => Promise<void>) => {",
		"  const handleCreateVersions = () =>",
		"export async function load(",
		"  start() {",
		"  async start(id: string) {",
		"pub fn changes(args: &[String]) -> anyhow::Result<Vec<Change>> {",
		"impl App {",
		"    def run(self):",
		"class Upload extends Base {",
	} {
		if !IsDefinition(line) {
			t.Errorf("%s", line)
		}
	}
	for _, line := range []string{"    if (a) {", "  } catch (error) {", "  const options = {", "    runUpload(async () => {", "  return (", "jobs:", "    try {"} {
		if IsDefinition(line) {
			t.Errorf("%s", line)
		}
	}
}

func TestEnclosingOnEmptyAndBlankInput(t *testing.T) {
	eq(t, Enclosing([]string{"", "  "}, 5, 5), []int{})
	eq(t, Enclosing([]string{"fn a() {", "  x"}, 9, 5), []int{0})
}
