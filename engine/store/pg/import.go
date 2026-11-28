package pg

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/og-inframan/rak/engine/spec"
	"github.com/og-inframan/rak/engine/store"
)

// Import runs imp once (store.Importer says what that is). It takes
// Migrate's advisory lock, so two replicas booting together take turns and
// the second finds the file recorded; runs the file as one simple query in
// a transaction of its own (Postgres splits its statements, and a failure
// rolls all of them back); advances every sequence past the numbers its
// field holds; and records the file's sha256 in engine.migrations, beside
// Migrate's records (readRecord passes over it), all in that transaction.
func (d *DB) Import(ctx context.Context, app *spec.App, imp store.Import) (store.ImportResult, error) {
	src := imp.SQL
	src = bytes.TrimPrefix(src, []byte("\xef\xbb\xbf")) // a UTF-8 byte order mark
	sum := sha256.Sum256(imp.SQL)
	res := store.ImportResult{SHA256: hex.EncodeToString(sum[:])}
	fail := func(line int, err error) (store.ImportResult, error) {
		return res, &store.ImportError{Name: imp.Name, Line: line, Err: err}
	}
	if !utf8.Valid(src) {
		return fail(0, errors.New("the file is not UTF-8 text"))
	}
	text := string(src)
	stmts, err := statements(text)
	if err != nil {
		return fail(err.line, err)
	}
	for _, s := range stmts {
		if why := transactionControl(s); why != "" {
			return fail(s.line, errors.New(why))
		}
	}
	if len(stmts) == 0 {
		return res, nil // nothing to run: comments, or nothing at all
	}
	tables, terr := store.Tables(app)
	if terr != nil {
		return res, terr
	}
	err2 := pgx.BeginFunc(ctx, d.pool, func(ptx pgx.Tx) error {
		for _, s := range []string{
			"SELECT pg_advisory_xact_lock(" + fmt.Sprint(migrateLock) + ")",
			`CREATE SCHEMA IF NOT EXISTS "engine"`,
			engineTables,
		} {
			if _, err := ptx.Exec(ctx, s); err != nil {
				return fmt.Errorf("pg: import: %w", err)
			}
		}
		var done bool
		if err := ptx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM "engine"."migrations" WHERE "import_sha256" = $1)`,
			res.SHA256).Scan(&done); err != nil {
			return fmt.Errorf("pg: import: %w", err)
		}
		if done {
			return nil
		}
		if err := runImport(ctx, ptx, text, stmts); err != nil {
			return err
		}
		seqs, err := advanceSequences(ctx, ptx, app, tables)
		if err != nil {
			return err
		}
		if _, err := ptx.Exec(ctx, `INSERT INTO "engine"."migrations" ("app", "statements", "objects", "import_sha256")
VALUES ($1, $2, COALESCE((SELECT "objects" FROM "engine"."migrations" WHERE "import_sha256" IS NULL ORDER BY "id" DESC LIMIT 1), '{}'::jsonb), $3)`,
			app.Name, []string{"-- the import " + imp.Name}, res.SHA256); err != nil {
			return fmt.Errorf("pg: import: %w", err)
		}
		res.Ran, res.Sequences = true, seqs
		return nil
	})
	if err2 != nil {
		var ie *store.ImportError
		if errors.As(err2, &ie) {
			ie.Name = imp.Name
		}
		res.Ran, res.Sequences = false, nil
		return res, err2
	}
	return res, nil
}

// runImport runs the file, and is the *store.ImportError of the statement
// the database refused: the line its position names, else the line of the
// statement that failed.
func runImport(ctx context.Context, ptx pgx.Tx, text string, stmts []statement) error {
	mrr := ptx.Conn().PgConn().Exec(ctx, text)
	done := 0
	var failed error
	for mrr.NextResult() {
		if _, err := mrr.ResultReader().Close(); err != nil {
			failed = err
			break
		}
		done++
	}
	if err := mrr.Close(); err != nil && failed == nil {
		failed = err
	}
	if failed == nil {
		return nil
	}
	var pe *pgconn.PgError
	if !errors.As(failed, &pe) {
		return fmt.Errorf("pg: import: %w", failed) // the database, not the file: tried again
	}
	line := 0
	switch {
	case pe.Position > 0:
		line = lineAt(text, int(pe.Position))
	case done < len(stmts):
		line = stmts[done].line
	}
	return &store.ImportError{Line: line, Err: errors.New(sqlSentence(pe))}
}

// sqlSentence is what Postgres said, as one sentence: its message, the
// detail and the hint, and its code.
func sqlSentence(pe *pgconn.PgError) string {
	s := pe.Message
	if pe.Detail != "" {
		s += ": " + strings.TrimRight(pe.Detail, ".")
	}
	if pe.Hint != "" {
		s += " (hint: " + strings.TrimRight(pe.Hint, ".") + ")"
	}
	return s + " [SQLSTATE " + pe.Code + "]"
}

// lineAt is the line of the 1-based character position pos in text.
func lineAt(text string, pos int) int {
	line, i := 1, 1
	for _, r := range text {
		if i >= pos {
			break
		}
		if r == '\n' {
			line++
		}
		i++
	}
	return line
}

// advanceSequences moves each sequence field's sequence on to the largest
// number its field holds (the digits after its prefix), where that is at
// least its start: the next row made takes the number after it.
func advanceSequences(ctx context.Context, ptx pgx.Tx, app *spec.App, tables []*store.Table) (map[string]int64, error) {
	made := map[string]bool{}
	for _, t := range tables {
		made[t.Name] = true
	}
	out := map[string]int64{}
	for _, c := range app.Collections {
		if c == nil || !made[c.Name] {
			continue
		}
		for _, f := range c.Fields {
			if f == nil || f.Type != spec.TypeSequence {
				continue
			}
			start := f.Start
			if start == 0 {
				start = 1
			}
			col := quote(f.Name)
			var most *int64
			err := ptx.QueryRow(ctx, "SELECT max(substr("+col+", $1::int + 1)::bigint) FROM "+qualified(appSchema, c.Name)+
				" WHERE left("+col+", $1::int) = $2::text AND substr("+col+", $1::int + 1) ~ '^[0-9]{1,18}$'",
				utf8.RuneCountInString(f.Prefix), f.Prefix).Scan(&most)
			if err != nil {
				return nil, fmt.Errorf("pg: import: the numbers of %s.%s: %w", c.Name, f.Name, err)
			}
			if most == nil || *most < start {
				continue
			}
			name := c.Name + "." + f.Name
			if _, err := ptx.Exec(ctx, `INSERT INTO "engine"."sequences" ("name", "value") VALUES ($1::text, $2::bigint)
ON CONFLICT ("name") DO UPDATE SET "value" = GREATEST("engine"."sequences"."value", EXCLUDED."value")`, name, *most); err != nil {
				return nil, fmt.Errorf("pg: import: the sequence %s: %w", name, err)
			}
			out[name] = *most
		}
	}
	return out, nil
}

// statement is one statement of an import file: the line it starts on and
// its first two words, upper-cased.
type statement struct {
	line        int
	first, next string
}

// transactionControl is why s is refused in an import, "" for no reason:
// the file runs in a transaction of the engine's, which a BEGIN, COMMIT or
// ROLLBACK of its own would end, and a part of it would stay.
func transactionControl(s statement) string {
	switch {
	case s.first == "BEGIN", s.first == "START", s.first == "COMMIT", s.first == "END", s.first == "ROLLBACK",
		s.first == "ABORT", s.first == "PREPARE" && s.next == "TRANSACTION":
		return s.first + " is a transaction's: the import runs in one transaction of the engine's, all of it or none, so take every BEGIN, COMMIT and ROLLBACK out of the file"
	}
	return ""
}

// lexError is a file the lexer cannot read to its end.
type lexError struct {
	line int
	msg  string
}

func (e *lexError) Error() string { return e.msg }

// statements are the statements of an SQL file as Postgres splits them at
// its semicolons: outside quotes ('…', E'…', "…", $tag$…$tag$) and
// comments (-- and nested /* */). An empty statement is none.
func statements(src string) ([]statement, *lexError) {
	var out []statement
	var cur *statement
	line := 1
	word := func(w string) {
		if cur == nil {
			cur = &statement{line: line, first: strings.ToUpper(w)}
			return
		}
		if cur.next == "" {
			cur.next = strings.ToUpper(w)
		}
	}
	begin := func() {
		if cur == nil {
			cur = &statement{line: line}
		}
	}
	for i := 0; i < len(src); {
		c := src[i]
		switch {
		case c == '\n':
			line++
			i++
		case c == ' ' || c == '\t' || c == '\r' || c == '\f' || c == '\v':
			i++
		case c == ';':
			if cur != nil {
				out = append(out, *cur)
				cur = nil
			}
			i++
		case c == '-' && i+1 < len(src) && src[i+1] == '-':
			for i < len(src) && src[i] != '\n' {
				i++
			}
		case c == '/' && i+1 < len(src) && src[i+1] == '*':
			at := line
			depth := 0
			for i < len(src) {
				switch {
				case src[i] == '/' && i+1 < len(src) && src[i+1] == '*':
					depth++
					i += 2
				case src[i] == '*' && i+1 < len(src) && src[i+1] == '/':
					depth--
					i += 2
				default:
					if src[i] == '\n' {
						line++
					}
					i++
				}
				if depth == 0 {
					break
				}
			}
			if depth != 0 {
				return nil, &lexError{line: at, msg: "a /* comment is never closed with */"}
			}
		case c == '\'' || ((c == 'E' || c == 'e') && i+1 < len(src) && src[i+1] == '\'' && !wordBefore(src, i)):
			begin()
			at := line
			escapes := c != '\''
			if escapes {
				i++
			}
			i++ // the opening quote
			closed := false
			for i < len(src) {
				switch {
				case escapes && src[i] == '\\' && i+1 < len(src):
					if src[i+1] == '\n' {
						line++
					}
					i += 2
				case src[i] == '\'' && i+1 < len(src) && src[i+1] == '\'':
					i += 2
				case src[i] == '\'':
					i++
					closed = true
				default:
					if src[i] == '\n' {
						line++
					}
					i++
				}
				if closed {
					break
				}
			}
			if !closed {
				return nil, &lexError{line: at, msg: "a quoted string is never closed with '"}
			}
		case c == '"':
			begin()
			at := line
			i++
			closed := false
			for i < len(src) && !closed {
				switch {
				case src[i] == '"' && i+1 < len(src) && src[i+1] == '"':
					i += 2
				case src[i] == '"':
					i++
					closed = true
				default:
					if src[i] == '\n' {
						line++
					}
					i++
				}
			}
			if !closed {
				return nil, &lexError{line: at, msg: `a quoted name is never closed with "`}
			}
		case c == '$' && !wordBefore(src, i):
			tag, ok := dollarTag(src, i)
			if !ok {
				begin()
				i++ // $1, a parameter, or a $ of an operator
				break
			}
			begin()
			at := line
			end := strings.Index(src[i+len(tag):], tag)
			if end < 0 {
				return nil, &lexError{line: at, msg: "a " + tag + " quote is never closed with " + tag}
			}
			body := src[i : i+len(tag)+end+len(tag)]
			line += strings.Count(body, "\n")
			i += len(body)
		case isWordStart(c):
			j := i
			for j < len(src) && isWordPart(src[j]) {
				j++
			}
			word(src[i:j])
			i = j
		default:
			begin()
			i++
		}
	}
	if cur != nil {
		out = append(out, *cur)
	}
	return out, nil
}

// dollarTag is the $tag$ (or $$) that opens a dollar quote at i.
func dollarTag(src string, i int) (string, bool) {
	j := i + 1
	if j < len(src) && src[j] == '$' {
		return "$$", true
	}
	if j >= len(src) || !isWordStart(src[j]) {
		return "", false
	}
	for j < len(src) && isWordPart(src[j]) && src[j] != '$' {
		j++
	}
	if j < len(src) && src[j] == '$' {
		return src[i : j+1], true
	}
	return "", false
}

// wordBefore says src[i] continues a word (E'…' is a string only as a
// word of its own; a $ in a name is part of it).
func wordBefore(src string, i int) bool { return i > 0 && isWordPart(src[i-1]) }

func isWordStart(c byte) bool {
	return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= 0x80
}

func isWordPart(c byte) bool { return isWordStart(c) || c >= '0' && c <= '9' || c == '$' }
