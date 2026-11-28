package pg

import (
	"fmt"
	"testing"
)

func TestTheImportsStatements(t *testing.T) {
	for _, c := range []struct {
		src  string
		want string // each statement: line first next
	}{
		{"", ""},
		{"-- a comment\n/* and /* a nested */ one */ ;; ", ""},
		{"INSERT INTO a SELECT 1;\nINSERT INTO b\n  SELECT 2", "1 INSERT INTO|2 INSERT INTO"},
		{"select 'a;b' ; select \"x;\"\"y\" ;\nselect E'it\\'s; fine', 2", "1 SELECT |1 SELECT |2 SELECT "},
		{"DO $$ BEGIN\n  PERFORM 1; COMMIT;\nEND $$;\nSELECT 3", "1 DO |4 SELECT "},
		{"CREATE FUNCTION f() RETURNS int AS $body$ SELECT 1; $body$ LANGUAGE sql;\nend", "1 CREATE FUNCTION|2 END "},
		{"SELECT $1, a$b, 'x''y;' FROM t; begin", "1 SELECT A$B|1 BEGIN "},
		{"\n\n  Commit  ;", "3 COMMIT "},
		{"prepare transaction 'x'; prepare q AS SELECT 1", "1 PREPARE TRANSACTION|1 PREPARE Q"},
	} {
		stmts, err := statements(c.src)
		if err != nil {
			t.Errorf("%q: %v", c.src, err)
			continue
		}
		got := ""
		for i, s := range stmts {
			if i > 0 {
				got += "|"
			}
			got += fmt.Sprintf("%d %s %s", s.line, s.first, s.next)
		}
		if got != c.want {
			t.Errorf("%q:\n got %q\nwant %q", c.src, got, c.want)
		}
	}
	for src, line := range map[string]int{
		"SELECT 1;\nSELECT 'never": 2,
		"\n/* never":               2,
		"SELECT \"x":               1,
		"SELECT 1;\n\n$q$ body":    3,
	} {
		if _, err := statements(src); err == nil || err.line != line {
			t.Errorf("%q: %v, want an error on line %d", src, err, line)
		}
	}
}

func TestTransactionControlIsRefused(t *testing.T) {
	for first, refused := range map[string]bool{"BEGIN": true, "START": true, "COMMIT": true, "END": true,
		"ROLLBACK": true, "ABORT": true, "INSERT": false, "DO": false, "SAVEPOINT": false, "SET": false} {
		if got := transactionControl(statement{first: first}) != ""; got != refused {
			t.Errorf("%s: refused %v", first, got)
		}
	}
	if transactionControl(statement{first: "PREPARE", next: "TRANSACTION"}) == "" ||
		transactionControl(statement{first: "PREPARE", next: "Q"}) != "" {
		t.Error("PREPARE")
	}
}

func TestLineAt(t *testing.T) {
	text := "ab\nцд\n\nx"
	for pos, line := range map[int]int{1: 1, 3: 1, 4: 2, 5: 2, 7: 3, 8: 4, 99: 4} {
		if got := lineAt(text, pos); got != line {
			t.Errorf("position %d: line %d, want %d", pos, got, line)
		}
	}
}
