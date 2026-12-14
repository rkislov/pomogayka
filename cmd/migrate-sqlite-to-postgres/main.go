package main

import (
	"database/sql"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"os"
	"sort"
	"strings"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/joho/godotenv"
	pomogayka "github.com/rkislov/pomogayka"
	"github.com/rkislov/pomogayka/internal/db"
	_ "modernc.org/sqlite"
)

var tables = []string{"tenants", "users", "queues", "tickets", "comments", "notification_templates", "ticket_counters", "tenant_domains", "tenant_ldap_settings", "email_mailboxes", "tenant_sip_settings", "user_sip_credentials", "user_phones", "call_logs", "mattermost_links"}

func main() {
	_ = godotenv.Load()
	source := flag.String("sqlite", env("SQLITE_DATABASE_URL", "file:data/pomogayka.db"), "source SQLite URL")
	target := flag.String("postgres", env("POSTGRES_DATABASE_URL", env("DATABASE_URL", "")), "target PostgreSQL URL")
	dry := flag.Bool("dry-run", false, "validate connections and source counts without writing")
	replace := flag.Bool("replace", false, "replace existing destination data in one transaction")
	flag.Parse()
	if err := migrate(*source, *target, *dry, *replace); err != nil {
		log.Fatal(err)
	}
}

func migrate(source, target string, dry, replace bool) error {
	if d, e := db.DetectDialect(source); e != nil || d != db.DialectSQLite {
		return fmt.Errorf("source must be SQLite")
	}
	if d, e := db.DetectDialect(target); e != nil || d != db.DialectPostgres {
		return fmt.Errorf("target must be PostgreSQL")
	}
	sep := "?"
	if strings.Contains(source, "?") {
		sep = "&"
	}
	source += sep + "mode=ro"
	src, e := sql.Open("sqlite", source)
	if e != nil {
		return e
	}
	defer src.Close()
	src.SetMaxOpenConns(1)
	dst, e := sql.Open("pgx", target)
	if e != nil {
		return e
	}
	defer dst.Close()
	if e = dst.Ping(); e != nil {
		return e
	}
	snapshot, e := src.Begin()
	if e != nil {
		return e
	}
	defer snapshot.Rollback()
	available := map[string]bool{}
	for _, table := range tables {
		var n int
		e = snapshot.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name=?`, table).Scan(&n)
		if e != nil {
			return e
		}
		if n == 0 {
			continue
		}
		available[table] = true
		if e = snapshot.QueryRow(`SELECT COUNT(*) FROM ` + quote(table)).Scan(&n); e != nil {
			return e
		}
		log.Printf("source %-24s %d", table, n)
	}
	cols, e := columns(snapshot, "users")
	if e != nil {
		return e
	}
	hasTenant := false
	for _, c := range cols {
		if c == "tenant_id" {
			hasTenant = true
		}
	}
	if !hasTenant {
		return fmt.Errorf("upgrade SQLite with current server before migrating")
	}
	if dry {
		log.Println("dry-run complete; no changes made")
		return nil
	}
	names, e := fs.Glob(pomogayka.Content, "migrations/postgres/*.sql")
	if e != nil {
		return e
	}
	sort.Strings(names)
	for _, name := range names {
		b, e := pomogayka.Content.ReadFile(name)
		if e != nil {
			return e
		}
		if _, e = dst.Exec(string(b)); e != nil {
			return fmt.Errorf("schema %s: %w", name, e)
		}
	}
	tx, e := dst.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	for _, table := range tables {
		var n int
		if e = tx.QueryRow(`SELECT COUNT(*) FROM ` + quote(table)).Scan(&n); e != nil {
			return e
		}
		if n > 0 && !replace {
			return fmt.Errorf("destination is not empty; use an empty database or explicit -replace")
		}
	}
	if replace {
		quoted := []string{}
		for _, t := range append(append([]string{}, tables...), "mattermost_link_codes") {
			quoted = append(quoted, quote(t))
		}
		if _, e = tx.Exec(`TRUNCATE TABLE ` + strings.Join(quoted, ",")); e != nil {
			return e
		}
	}
	for _, table := range tables {
		if !available[table] {
			continue
		}
		if e = copyRows(snapshot, tx, table); e != nil {
			return e
		}
	}
	// Restore self-referencing manager links after every user exists.
	if available["users"] {
		cols, _ := columns(snapshot, "users")
		hasManager := false
		for _, c := range cols {
			if c == "manager_id" {
				hasManager = true
			}
		}
		if hasManager {
			rows, e := snapshot.Query(`SELECT id,manager_id FROM users WHERE manager_id IS NOT NULL AND manager_id!=''`)
			if e != nil {
				return e
			}
			for rows.Next() {
				var id, manager string
				if e = rows.Scan(&id, &manager); e != nil {
					rows.Close()
					return e
				}
				if _, e = tx.Exec(`UPDATE users SET manager_id=$1 WHERE id=$2`, manager, id); e != nil {
					rows.Close()
					return e
				}
			}
			e = rows.Err()
			rows.Close()
			if e != nil {
				return e
			}
		}
	}
	if e = tx.Commit(); e != nil {
		return e
	}
	log.Println("Migration completed; all data committed atomically. One-time link codes were not transferred.")
	return nil
}

func columns(tx *sql.Tx, table string) ([]string, error) {
	rows, e := tx.Query(`PRAGMA table_info(` + quote(table) + `)`)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var cid, notnull, pk int
		var name, typ string
		var def any
		if e = rows.Scan(&cid, &name, &typ, &notnull, &def, &pk); e != nil {
			return nil, e
		}
		out = append(out, name)
	}
	return out, rows.Err()
}
func copyRows(src, dst *sql.Tx, table string) error {
	cols, e := columns(src, table)
	if e != nil {
		return e
	}
	quoted := make([]string, len(cols))
	marks := make([]string, len(cols))
	for i, c := range cols {
		quoted[i] = quote(c)
		marks[i] = fmt.Sprintf("$%d", i+1)
	}
	rows, e := src.Query(`SELECT ` + strings.Join(quoted, ",") + ` FROM ` + quote(table))
	if e != nil {
		return e
	}
	defer rows.Close()
	query := `INSERT INTO ` + quote(table) + ` (` + strings.Join(quoted, ",") + `) VALUES (` + strings.Join(marks, ",") + `)`
	n := 0
	for rows.Next() {
		values := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range values {
			ptrs[i] = &values[i]
		}
		if e = rows.Scan(ptrs...); e != nil {
			return e
		}
		for i, c := range cols {
			if table == "users" && c == "manager_id" {
				values[i] = nil
			}
		}
		if _, e = dst.Exec(query, values...); e != nil {
			return fmt.Errorf("copy %s: %w", table, e)
		}
		n++
	}
	if e = rows.Err(); e != nil {
		return e
	}
	var count int
	if e = dst.QueryRow(`SELECT COUNT(*) FROM ` + quote(table)).Scan(&count); e != nil {
		return e
	}
	if count != n {
		return fmt.Errorf("count mismatch for %s: %d != %d", table, count, n)
	}
	log.Printf("copied %-24s %d", table, n)
	return nil
}
func quote(s string) string { return `"` + strings.ReplaceAll(s, `"`, `""`) + `"` }
func env(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}
