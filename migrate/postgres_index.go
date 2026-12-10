package migrate

import (
	"fmt"
	"strings"

	"github.com/goforj/goforj/schema"
	"gorm.io/gorm"
)

// applyConcurrentIndex reconciles DDL and history across PostgreSQL's required commit boundary.
// The caller holds the same session advisory lock during inspection, DDL and the history write.
func applyConcurrentIndex(db *gorm.DB, index schema.ConcurrentIndex, statement string) error {
	// Resolve both objects in the table's namespace. An unqualified DROP could
	// otherwise remove a same-named index earlier on the connection's search path.
	const inspect = `
SELECT format('%I.%I', ns.nspname, ?::text),
       obj.oid IS NOT NULL,
       COALESCE(idx.indrelid = tbl.oid, false),
       COALESCE(idx.indisvalid AND idx.indisready AND idx.indislive, false),
       COALESCE(pg_get_indexdef(idx.indexrelid) = format('CREATE %sINDEX %I ON %I.%I USING %I (%s)',
           CASE WHEN ? THEN 'UNIQUE ' ELSE '' END, ?::text, ns.nspname, tbl.relname, 'btree',
           (SELECT string_agg(quote_ident(col), ', ' ORDER BY pos)
            FROM unnest(string_to_array(?::text, ',')) WITH ORDINALITY AS cols(col, pos)))
           AND NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conindid = idx.indexrelid AND contype IN ('p','u','x')), false)
FROM pg_class tbl
JOIN pg_namespace ns ON ns.oid = tbl.relnamespace
LEFT JOIN pg_class obj ON obj.relnamespace = ns.oid AND obj.relname = ?
LEFT JOIN pg_index idx ON idx.indexrelid = obj.oid
WHERE tbl.oid = quote_ident(?::text)::regclass`
	var qualified string
	var exists, onTable, valid, matches bool
	err := db.Raw(inspect, index.Name, index.Unique, index.Name, strings.Join(index.Columns, ","), index.Name, index.Table).
		Row().Scan(&qualified, &exists, &onTable, &valid, &matches)
	if err != nil {
		return fmt.Errorf("inspect index %s on %s: %w", index.Name, index.Table, err)
	}
	if exists && !onTable {
		return fmt.Errorf("%s already names an object other than an index on %s", qualified, index.Table)
	}
	if index.Drop {
		if !exists {
			return nil
		}
		return db.Exec("DROP INDEX CONCURRENTLY " + qualified).Error
	}
	if !exists {
		return db.Exec(statement).Error
	}
	if !valid {
		return fmt.Errorf("index %s is invalid or unfinished; inspect it and repair or remove it before retrying", qualified)
	}
	if !matches {
		return fmt.Errorf("existing index %s differs from the requested definition; inspect it before retrying", qualified)
	}
	return nil
}

// previewConcurrentDrop shows the same qualified target as execution when the table exists.
// A preceding pending change can create the table, so a fresh preview can only show the logical name.
func previewConcurrentDrop(db *gorm.DB, index schema.ConcurrentIndex, fallback string) (string, error) {
	const query = `SELECT COALESCE((
    SELECT format('DROP INDEX CONCURRENTLY %I.%I', ns.nspname, ?::text)
    FROM pg_class tbl JOIN pg_namespace ns ON ns.oid = tbl.relnamespace
    WHERE tbl.oid = to_regclass(quote_ident(?::text))
), ?::text)`
	var statement string
	err := db.Raw(query, index.Name, index.Table, fallback).Row().Scan(&statement)
	return statement, err
}
