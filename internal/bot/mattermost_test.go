package bot

import (
	"database/sql"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rkislov/pomogayka/internal/db"
)

func TestMattermostCommandsTenantAndRoles(t *testing.T) {
	raw, e := sql.Open("sqlite", "file:"+filepath.Join(t.TempDir(), "mm.db")+"?_pragma=foreign_keys(ON)")
	if e != nil {
		t.Fatal(e)
	}
	defer raw.Close()
	raw.SetMaxOpenConns(1)
	files, _ := filepath.Glob("../../migrations/sqlite/*.sql")
	for _, f := range files {
		b, e := os.ReadFile(f)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = raw.Exec(string(b)); e != nil {
			t.Fatal(e)
		}
	}
	for _, q := range []string{
		`INSERT INTO ticket_counters(name,value) VALUES('tickets:t1',2)`,
		`INSERT INTO tenants(id,name,slug,created_at) VALUES('t1','One','one','2026-01-01'),('t2','Two','two','2026-01-01')`,
		`INSERT INTO users(id,tenant_id,email,full_name,role,created_at) VALUES('c1','t1','client@one','Client','client','2026-01-01'),('c2','t1','other@one','Other','client','2026-01-01'),('c3','t2','foreign@two','Foreign','client','2026-01-01'),('a1','t1','agent@one','Agent','agent','2026-01-01')`,
		`INSERT INTO mattermost_links(tenant_id,user_id,mattermost_user_id) VALUES('t1','c1','mm-client'),('t1','a1','mm-agent')`,
		`INSERT INTO tickets(id,tenant_id,number,title,description,status,priority,author_id,created_at,updated_at) VALUES('own','t1','P-00001','Own ticket','Description','new','medium','c1','2026-01-01','2026-01-01'),('other','t1','P-00002','Other ticket','Description','new','medium','c2','2026-01-01','2026-01-01'),('foreign','t2','P-00001','Secret ticket','Description','new','medium','c3','2026-01-01','2026-01-01')`,
	} {
		if _, e = raw.Exec(q); e != nil {
			t.Fatal(e)
		}
	}
	store := db.NewStore(&db.Conn{SQL: raw, Dialect: db.DialectSQLite})
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-token" {
			t.Error("missing auth")
		}
		if r.URL.Path == "/api/v4/users/me" {
			w.Header().Set("Content-Type", "application/json")
			w.Write([]byte(`{"id":"bot"}`))
			return
		}
		w.WriteHeader(404)
	}))
	defer api.Close()
	bot, e := NewMattermost(api.URL, "test-token", "one", store)
	if e != nil {
		t.Fatal(e)
	}
	for _, c := range []struct{ sender, cmd, want string }{
		{"stranger", "!list", "Привяжите"},
		{"mm-client", "!ticket P-00001", "Own ticket"},
		{"mm-client", "!ticket P-00002", "нет доступа"},
		{"mm-client", "!take P-00001", "Доступно специалистам"},
		{"mm-agent", "!take P-00001", "в работу"},
		{"mm-client", "!comment P-00001 Спасибо", "Ответ добавлен"},
		{"mm-client", "!new VPN | Не работает соединение", "Создана"},
	} {
		if got := bot.command(c.sender, c.cmd); !strings.Contains(got, c.want) {
			t.Errorf("%s: %q, want %q", c.cmd, got, c.want)
		}
	}
	if got := bot.command("mm-client", "!list"); strings.Contains(got, "Secret") || strings.Contains(got, "Other ticket") {
		t.Fatal("leaked tickets", got)
	}
	own, e := store.GetTicket("own")
	if e != nil || own.AssigneeID == nil || *own.AssigneeID != "a1" {
		t.Fatal("assignment failed")
	}
}
