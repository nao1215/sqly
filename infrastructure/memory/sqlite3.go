// Package memory handle sqlite3 in memory mode
package memory

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/nao1215/sqly/config"
	"github.com/nao1215/sqly/domain/model"
	"github.com/nao1215/sqly/domain/repository"
	"github.com/nao1215/sqly/domain/sqltext"
	infra "github.com/nao1215/sqly/infrastructure"

	"github.com/nao1215/filesql/dialect"
)

// SQLite3Repository is the session database's SQL access: the in-memory SQLite
// database every imported table lives in. It satisfies
// repository.SQLite3Repository, which is what the interactor depends on.
type SQLite3Repository struct {
	db *sql.DB
}

// The interactor takes the interface so a test can put a mock in its place;
// this keeps the concrete type from drifting away from it.
var _ repository.SQLite3Repository = (*SQLite3Repository)(nil)

// NewSQLite3Repository returns the repository over the session database db.
// It returns the concrete type rather than repository.SQLite3Repository: the
// caller decides which interface it needs, and di hands it on as the one the
// interactor declares.
func NewSQLite3Repository(db config.MemoryDB) *SQLite3Repository {
	return &SQLite3Repository{db: db}
}

// inTx runs fn inside a transaction on the session database, delegating the
// commit, the rollback, and the reporting of a cleanup failure to the single
// implementation in the infrastructure package. Every method here used to spell
// that out itself as a deferred rollback whose error was discarded, which meant
// eight places could drift apart and none of them could report a rollback that
// failed. The success path commits and never rolls back afterwards, so a
// sql.ErrTxDone from a rollback is a real defect rather than the expected
// no-op it used to be.
func (r *SQLite3Repository) inTx(ctx context.Context, fn func(tx *sql.Tx) error) error {
	_, err := infra.WithTransaction(ctx, infra.SQLTxBeginner{DB: r.db}, fn)
	return err
}

// TablesName return all table name in import order.
// SQLite's own bookkeeping tables (sqlite_sequence, sqlite_stat1) are excluded,
// as is the one filesql keeps to remember where an ACH or Fedwire table was
// loaded from. Each prefix is reserved by the layer that owns it: SQLite refuses
// to create a table under sqlite_, and filesql refuses an import whose table
// name would fall under _filesql_. Nothing a user imports can therefore be
// hidden by the exclusions.
// Rows are ordered by sqlite_master.rowid, which is assigned in CREATE order, so
// the result follows the order the source files were imported.
func (r *SQLite3Repository) TablesName(ctx context.Context) ([]*model.Table, error) {
	tables := []*model.Table{}
	err := r.inTx(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx,
			"SELECT name FROM sqlite_master WHERE type = 'table'"+
				" AND name NOT LIKE 'sqlite_%'"+
				` AND name NOT LIKE '\_filesql\_%' ESCAPE '\'`+
				" ORDER BY rowid")
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()

		var name string
		for rows.Next() {
			if err := rows.Scan(&name); err != nil {
				return err
			}
			tables = append(tables, model.NewTable(name, model.Header{}, []model.Record{}))
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	return tables, nil
}

// SchemaObjects returns every queryable table and view in the session: base
// tables and views in the main schema plus TEMP tables and views. It backs
// .tables, which should enumerate everything the user can query, not only the
// file-imported base tables that write-back targets. The reserved sqlite_ and
// _filesql_ prefixes are excluded: no import can produce a name under either, so
// the exclusion hides only the two layers' own bookkeeping. Names are sorted for
// stable output.
//
// Each returned table carries the raw object name in Name() and the owning schema
// ("main" or "temp") as the single Header entry, so .tables can disambiguate a
// main object and a same-named temp object instead of collapsing them. UNION ALL
// (not UNION) keeps both rows of such a collision.
func (r *SQLite3Repository) SchemaObjects(ctx context.Context) ([]*model.Table, error) {
	const reserved = ` AND name NOT LIKE 'sqlite_%' AND name NOT LIKE '\_filesql\_%' ESCAPE '\' `
	const query = "SELECT name, 'main' AS schema_name FROM sqlite_master " +
		"WHERE type IN ('table', 'view')" + reserved +
		"UNION ALL " +
		"SELECT name, 'temp' AS schema_name FROM sqlite_temp_master " +
		"WHERE type IN ('table', 'view')" + reserved +
		"ORDER BY name"

	tables := []*model.Table{}
	err := r.inTx(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, query)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()

		var name, schemaName string
		for rows.Next() {
			if err := rows.Scan(&name, &schemaName); err != nil {
				return err
			}
			tables = append(tables, model.NewTable(name, model.Header{schemaName}, []model.Record{}))
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	return tables, nil
}

// List get records in the specified table
func (r *SQLite3Repository) List(ctx context.Context, tableName string) (*model.Table, error) {
	ref, err := r.resolveTableRef(ctx, tableName)
	if err != nil {
		return nil, err
	}
	table, err := r.Query(ctx, "SELECT * FROM "+ref)
	if err != nil {
		return nil, err
	}
	return table.WithName(tableName), nil
}

// Fingerprint returns a SHA-256 of a table's header and then every record in row
// order, each value spelled the way model.Cell prints it. Fields are
// length-prefixed so distinct shapes cannot collide (["a","b"] differs from
// ["ab"]), and each row opens with a separator no value can forge. A NULL is
// written as a length no string has, because it prints as the empty string and
// a format such as Parquet keeps the two apart. Every other value is preceded
// by its storage class for the same reason: the integer 1, the text '1' and a
// BLOB holding "1" all print as 1.
//
// It reads one row at a time rather than through List, which holds the whole
// table in memory to hash it once and drop it.
func (r *SQLite3Repository) Fingerprint(ctx context.Context, tableName string) (string, error) {
	ref, err := r.resolveTableRef(ctx, tableName)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	var lenBuf [8]byte
	writeField := func(f string) {
		binary.LittleEndian.PutUint64(lenBuf[:], uint64(len(f)))
		_, _ = h.Write(lenBuf[:])
		_, _ = io.WriteString(h, f)
	}
	writeNull := func() {
		binary.LittleEndian.PutUint64(lenBuf[:], ^uint64(0))
		_, _ = h.Write(lenBuf[:])
	}
	err = r.inTx(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, "SELECT * FROM "+ref) // #nosec G202 -- ref is a table name quoted by resolveTableRef, as List builds it
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()

		header, err := rows.Columns()
		if err != nil {
			return err
		}
		for _, col := range header {
			writeField(col)
		}
		scanDest := make([]any, len(header))
		values := make([]any, len(header))
		for i := range header {
			scanDest[i] = &values[i]
		}
		for rows.Next() {
			if err := rows.Scan(scanDest...); err != nil {
				return err
			}
			writeField("\x00")
			for _, v := range values {
				if v == nil {
					writeNull()
					continue
				}
				_, _ = h.Write([]byte{storageClassTag(v)})
				writeField(model.NewCell(v).String())
			}
		}
		return rows.Err()
	})
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// storageClassTag names the kind of value the driver returned, one byte per
// value of the fingerprint.
func storageClassTag(v any) byte {
	switch v.(type) {
	case int64:
		return 'i'
	case float64:
		return 'r'
	case string:
		return 't'
	case []byte:
		return 'b'
	default:
		return '?'
	}
}

// Header get table header name. The result is re-wrapped with the requested table
// name rather than the name extractTableName parses from the query, which would
// truncate a name containing spaces (e.g. "two words" -> "two").
func (r *SQLite3Repository) Header(ctx context.Context, tableName string) (*model.Table, error) {
	ref, err := r.resolveTableRef(ctx, tableName)
	if err != nil {
		return nil, err
	}
	table, err := r.Query(ctx, fmt.Sprintf("SELECT * FROM %s LIMIT 1", ref))
	if err != nil {
		return nil, err
	}
	return table.WithName(tableName), nil
}

// resolveTableRef returns the quoted SQL reference a helper command should query
// for tableName, disambiguating a literal dotted name from a schema-qualified one.
// It prefers the literal reading: when an object whose name is exactly tableName
// exists, the name is quoted whole (so `.dump "main.x"` reaches a table created as
// `CREATE TABLE "main.x"`); otherwise a "main."/"temp."-prefixed name keeps its
// schema-qualified quoting (so `.dump main.user` resolves the imported user table).
func (r *SQLite3Repository) resolveTableRef(ctx context.Context, tableName string) (string, error) {
	exists, err := r.objectExists(ctx, tableName)
	if err != nil {
		return "", err
	}
	if exists {
		return infra.Quote(tableName), nil
	}
	return infra.QuoteTableRef(tableName), nil
}

// objectExists reports whether a table or view whose name is exactly name exists
// in either the temp or main schema.
func (r *SQLite3Repository) objectExists(ctx context.Context, name string) (bool, error) {
	const query = "SELECT 1 FROM sqlite_temp_master WHERE name = ? AND type IN ('table', 'view') " +
		"UNION ALL SELECT 1 FROM sqlite_master WHERE name = ? AND type IN ('table', 'view') LIMIT 1"

	exists := false
	err := r.inTx(ctx, func(tx *sql.Tx) error {
		var dummy int
		err := tx.QueryRowContext(ctx, query, name, name).Scan(&dummy)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		exists = true
		return nil
	})
	if err != nil {
		return false, err
	}
	return exists, nil
}

// Query execute "SELECT" or "EXPLAIN" query
func (r *SQLite3Repository) Query(ctx context.Context, query string) (*model.Table, error) {
	var header []string
	// Each row is kept as the driver's native cells. model.Cell derives the
	// display string from that same value, so the strings the table and CSV
	// formats print and the scalars the JSON formats emit cannot disagree, and a
	// SQL NULL stays distinguishable from an empty string.
	cells := [][]model.Cell{}

	err := r.inTx(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, query)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()

		header, err = rows.Columns()
		if err != nil {
			return err
		}
		if len(header) == 0 {
			return repository.ErrNoRows
		}

		scanDest := make([]any, len(header))
		values := make([]any, len(header))
		for i := range header {
			scanDest[i] = &values[i]
		}

		for rows.Next() {
			if err := rows.Scan(scanDest...); err != nil {
				return err
			}
			row := make([]model.Cell, len(header))
			for i, value := range values {
				row[i] = model.NewCell(value)
			}
			cells = append(cells, row)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	return model.NewTableFromCells(extractTableName(query), header, cells)
}

// QueryEach runs query and hands its result to sink a row at a time: the
// column names, then each row, whose cell slice is reused for the next. It
// returns repository.ErrNoRows, as Query does, for a statement that produced no
// result columns, before sink is called at all.
func (r *SQLite3Repository) QueryEach(ctx context.Context, query string, sink model.RowSink) error {
	return r.inTx(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, query)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()

		header, err := rows.Columns()
		if err != nil {
			return err
		}
		if len(header) == 0 {
			return repository.ErrNoRows
		}
		if err := sink.Header(header); err != nil {
			return err
		}

		scanDest := make([]any, len(header))
		values := make([]any, len(header))
		for i := range header {
			scanDest[i] = &values[i]
		}
		row := make([]model.Cell, len(header))
		for rows.Next() {
			if err := rows.Scan(scanDest...); err != nil {
				return err
			}
			for i, value := range values {
				row[i] = model.NewCell(value)
			}
			if err := sink.Row(row); err != nil {
				return err
			}
		}
		return rows.Err()
	})
}

// extractTableName returns the object named by the query's first FROM clause. It
// names the result table, which is what an Excel export uses as its worksheet
// name, so a query with no FROM (or none that names anything) yields "" and the
// writer falls back to its own name.
//
// The FROM is found through sqltext rather than by splitting the query into
// words. A word split cannot tell code from the rest: it read the "from" of a
// trailing comment, of a string literal, and of a column aliased `from` as the
// clause, and then read the word after it — which, when that "from" was the last
// word, was past the end of the list.
// The query reaching this repository has already been translated, so it is
// SQLite whatever the caller wrote it in, which is the dialect every question
// below is asked in.
func extractTableName(query string) string {
	for token := range sqltext.Tokens(query, dialect.SQLite) {
		if token.Kind == sqltext.Word && strings.EqualFold(token.Text(query), "FROM") {
			return firstIdentifier(query[token.End:])
		}
	}
	return ""
}

// firstIdentifier returns the table reference that opens s, with one layer of
// SQLite quoting removed from each of its parts. A schema qualifier is part of
// the reference, so both main.people and "main"."people" are read whole, and the
// comments a query may put between FROM and its table are skipped.
//
// It returns "" when s opens with something that is not a name — most often the
// "(" of a subquery, whose SELECT is not a table anyone can refer to.
func firstIdentifier(s string) string {
	var parts []string
	for {
		part, rest, ok := readIdentifierPart(sqltext.StripNoise(s, dialect.SQLite))
		if !ok {
			break
		}
		parts = append(parts, part)
		s = sqltext.StripNoise(rest, dialect.SQLite)
		if !strings.HasPrefix(s, ".") {
			break
		}
		s = s[1:]
	}
	return strings.Join(parts, ".")
}

// readIdentifierPart reads one part of a table reference off the front of s and
// returns it unquoted, together with what follows it. ok is false when s does not
// open with a name at all.
func readIdentifierPart(s string) (part, rest string, ok bool) {
	if s == "" {
		return "", s, false
	}
	if closer, quoted := identifierQuotes[s[0]]; quoted {
		end := strings.IndexByte(s[1:], closer)
		if end < 0 {
			return "", s, false // the quote never closes, so there is no name to read
		}
		return s[1 : 1+end], s[end+2:], true
	}
	// An unquoted name is a word as the statement scanner reads one, so the
	// two cannot disagree on where a name ends.
	for tok := range sqltext.Tokens(s, dialect.SQLite) {
		if tok.Kind == sqltext.Word && tok.Start == 0 {
			return s[:tok.End], s[tok.End:], true
		}
		break
	}
	return "", s, false
}

// identifierQuotes maps each character that opens a quoted identifier in SQLite
// to the one that closes it.
var identifierQuotes = map[byte]byte{'`': '`', '"': '"', '[': ']'}

// Exec execute "INSERT" or "UPDATE" or "DELETE" statement
//
// A statement with nothing executable in it — empty, whitespace, a bare ";", a
// comment — affects no rows and is not sent to the driver. The driver answers
// such a statement with a result that carries no underlying result, and reading a
// row count off that crashes rather than returning an error. Callers reach here
// with one when a dialect translation removes the only thing the statement held.
func (r *SQLite3Repository) Exec(ctx context.Context, statement string) (int64, error) {
	if sqltext.StripNoise(statement, dialect.SQLite) == "" {
		return 0, nil
	}

	var result sql.Result
	if err := r.inTx(ctx, func(tx *sql.Tx) error {
		var err error
		result, err = tx.ExecContext(ctx, statement)
		return err
	}); err != nil {
		return 0, err
	}
	return result.RowsAffected()
}
