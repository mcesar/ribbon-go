package define

import (
	"slices"
	"testing"

	"ribbon/internal/edits"
	"ribbon/internal/model"
)

func TestFindsTheWordUnderAColumn(t *testing.T) {
	check := func(line string, column int, want string, wantOK bool) {
		t.Helper()
		got, ok := WordAt(line, column)
		if got != want || ok != wantOK {
			t.Errorf("WordAt(%q, %d) = %q, %v; want %q, %v", line, column, got, ok, want, wantOK)
		}
	}
	check("  let total: PriceRow = x;", 14, "PriceRow", true)
	check("  let total: PriceRow = x;", 20, "PriceRow", true)
	check("  let total: PriceRow = x;", 21, "", false)
	check("a.$scope", 3, "$scope", true)
	check("x = 42", 4, "", false)
}

type rankCase struct {
	line string
	kind uint8
	ok   bool
}

func checkRank(t *testing.T, name string, cases []rankCase) {
	t.Helper()
	for _, c := range cases {
		kind, ok := rank(c.line, name)
		if ok != c.ok || (ok && kind != c.kind) {
			t.Errorf("rank(%q, %q) = %d, %v; want %d, %v", c.line, name, kind, ok, c.kind, c.ok)
		}
	}
}

func TestRanksDefinitionsAndSkipsImportsAndComments(t *testing.T) {
	checkRank(t, "PriceRow", []rankCase{
		{"export interface PriceRow {", 0, true},
		{"pub(crate) struct PriceRow<T> {", 0, true},
		{"export const PriceRow = styled.div``", 2, true},
		{"import type PriceRow from './row';", 0, false},
		{"// the type PriceRow holds", 0, false},
		{"const PriceRows = []", 0, false},
		{"  type PriceRow,", 0, false},
		{"the “type PriceRow” alias", 0, true},
		{"—type PriceRow = 1", 0, true},
		{"export { type PriceRow } from './row';", 0, false},
		{"type PriceRow struct {", 0, true},
	})
	checkRank(t, "Save", []rankCase{{"func (r *Repo) Save(ctx context.Context) error {", 1, true}})
	checkRank(t, "bail", []rankCase{{"macro_rules! bail {", 1, true}})
}

func TestFindsWholeWords(t *testing.T) {
	if got := FindWord("rate = priceRate + rate_x + rate;", "rate"); !slices.Equal(got, []edits.Range{{Start: 0, End: 4}, {Start: 28, End: 32}}) {
		t.Errorf("got %v", got)
	}
	if got := FindWord("é rate", "rate"); !slices.Equal(got, []edits.Range{{Start: 3, End: 7}}) {
		t.Errorf("got %v", got)
	}
	if len(FindWord("rates", "rate")) != 0 {
		t.Error("rates")
	}
}

func TestFindsMethods(t *testing.T) {
	name := "getLines"
	var cases []rankCase
	for _, line := range []string{
		"  getLines(billId: string, qr: QueryRunner): Promise<Line[]>;",
		"    async getLines(billId: string, qr: QueryRunner): Promise<Line[]> {",
		"  private static getLines<T>(rows: T[]): T[] {",
		"  getLines() {",
		"  getLines?(id: string): void;",
		"  async getLines(",
		"  getLines(billId: string,",
		"  getLines = async (id) => {",
		"  readonly getLines: Fn = (id: string) => [];",
		"  *getLines() {",
	} {
		cases = append(cases, rankCase{line, 1, true})
	}
	for _, line := range []string{"  getLines(bill.id, qr);", "getLines(a).then(x)", "  getLines: jest.fn(),", "  getLines = 5;", "  getLines(", "  getLines({ a: 1,", "  getLinesMore(a: T) {"} {
		cases = append(cases, rankCase{line, 0, false})
	}
	checkRank(t, name, cases)
}

func TestParsesGrepOutput(t *testing.T) {
	if got := parse("src/a.ts:12:type A = 1;\n", nil); !slices.Equal(got, []match{{"src/a.ts", 12, "type A = 1;"}}) {
		t.Errorf("got %v", got)
	}
	revision := "HEAD~1"
	if got := parse("HEAD~1:src/a.ts:3:x: y\n", &revision); !slices.Equal(got, []match{{"src/a.ts", 3, "x: y"}}) {
		t.Errorf("got %v", got)
	}
}

func TestTakesTheWholeDefinition(t *testing.T) {
	check := func(text string, index, first, last int) {
		t.Helper()
		f, l := extent(model.SplitLines(text), index)
		if f != first || l != last {
			t.Errorf("extent(%q, %d) = (%d, %d), want (%d, %d)", text, index, f, l, first, last)
		}
	}
	check("x\n/** A row. */\nexport interface Row {\n  id: string;\n  nested: { a: 1 };\n}\nafter", 2, 1, 5)
	check("type Id =\n  | string\n  | number;\nnext", 0, 0, 2)
	check("type Id int\nfunc x() {}", 0, 0, 0)
	check("#[derive(Debug)]\npub struct P {\n    a: u8,\n}\n", 1, 0, 3)
	check("fn f(\n    a: u8,\n) -> u8\nwhere\n    T: X,\n{\n    a\n}\nz", 0, 0, 7)
	check("class A:\n    x = 1\n\n    def f(self):\n        pass\nB = 2", 0, 0, 4)
}
