package migrate

import (
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/goforj/goforj/schema"
	"gorm.io/gorm"
)

// resolveIndexDrop targets the visible table even if an earlier namespace has a same-named index.
// A preview may precede creation of the owning table and can then show only the logical index name.
func resolveIndexDrop(db *gorm.DB, target schema.IndexTarget, concurrent, preview bool) (string, error) {
	var qualified string
	var owned bool
	var err error
	if db.Dialector.Name() == "postgres" {
		const query = `SELECT format('%I.%I', ns.nspname, ?::text), COALESCE(idx.indrelid = tbl.oid, false)
FROM pg_class tbl JOIN pg_namespace ns ON ns.oid = tbl.relnamespace
LEFT JOIN pg_class obj ON obj.relnamespace = ns.oid AND obj.relname = ?
LEFT JOIN pg_index idx ON idx.indexrelid = obj.oid
WHERE tbl.oid = to_regclass(quote_ident(?::text))`
		err = db.Raw(query, target.Name, target.Name, target.Table).Row().Scan(&qualified, &owned)
	} else {
		qualified, owned, err = sqliteIndexTarget(db, target)
	}
	if preview && errors.Is(err, sql.ErrNoRows) {
		qualified = quoteIdentifier(target.Name)
	} else if err != nil {
		return "", fmt.Errorf("resolve index %s on table %s: %w", target.Name, target.Table, err)
	} else if !preview && !owned {
		return "", fmt.Errorf("index %s does not belong to table %s", qualified, target.Table)
	}
	if concurrent {
		return "DROP INDEX CONCURRENTLY " + qualified, nil
	}
	return "DROP INDEX " + qualified, nil
}

// sqliteIndexTarget follows SQLite's table lookup order across temp, main, and attached databases.
func sqliteIndexTarget(db *gorm.DB, target schema.IndexTarget) (string, bool, error) {
	var databases []struct {
		Seq  int
		Name string
	}
	if err := db.Raw("PRAGMA database_list").Scan(&databases).Error; err != nil {
		return "", false, err
	}
	sort.Slice(databases, func(i, j int) bool {
		if databases[i].Name == "temp" || databases[j].Name == "temp" {
			return databases[i].Name == "temp" && databases[j].Name != "temp"
		}
		return databases[i].Seq < databases[j].Seq
	})
	for _, namespace := range databases {
		objects := quoteIdentifier(namespace.Name) + ".sqlite_schema"
		query := fmt.Sprintf(`SELECT EXISTS (
    SELECT 1 FROM %[1]s WHERE type='index' AND name=? COLLATE NOCASE AND tbl_name=t.name COLLATE NOCASE
) FROM %[1]s t WHERE t.type IN ('table','view') AND t.name=? COLLATE NOCASE`, objects)
		var owned bool
		err := db.Statement.ConnPool.QueryRowContext(db.Statement.Context, query, target.Name, target.Table).Scan(&owned)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		return quoteIdentifier(namespace.Name) + "." + quoteIdentifier(target.Name), owned, err
	}
	return "", false, sql.ErrNoRows
}

// quoteIdentifier preserves double quotes in a database alias supplied by SQLite.
func quoteIdentifier(name string) string {
	return `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
}
