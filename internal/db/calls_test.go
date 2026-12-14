package db

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	"github.com/rkislov/pomogayka/internal/models"
)

func callTestStore(t *testing.T) (*Store, *models.User, *models.User) {
	t.Helper()
	raw, err := sql.Open("sqlite", "file:"+filepath.Join(t.TempDir(), "test.db")+"?_pragma=foreign_keys(ON)")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { raw.Close() })
	raw.SetMaxOpenConns(1)
	files, err := filepath.Glob("../../migrations/sqlite/*.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = raw.Exec(string(b)); err != nil {
			t.Fatal(err)
		}
	}
	for _, q := range []string{
		`INSERT INTO tenants(id,name,slug,created_at) VALUES('t1','One','one','2026-01-01'),('t2','Two','two','2026-01-01')`,
		`INSERT INTO users(id,tenant_id,email,full_name,role,created_at) VALUES('a1','t1','agent@one','Agent','agent','2026-01-01'),('a2','t1','other@one','Other','agent','2026-01-01'),('a3','t2','agent@two','Foreign','agent','2026-01-01'),('c1','t1','client@one','Client','client','2026-01-01'),('c2','t2','client@two','Foreign client','client','2026-01-01')`,
		`INSERT INTO tickets(id,tenant_id,number,title,description,status,priority,author_id,created_at,updated_at) VALUES('ticket1','t1','P-00001','Test','Test','new','medium','c1','2026-01-01','2026-01-01'),('ticket2','t2','P-00001','Foreign','Test','new','medium','c2','2026-01-01','2026-01-01')`,
	} {
		if _, err = raw.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	s := NewStore(&Conn{SQL: raw, Dialect: DialectSQLite})
	a, _ := s.GetUserByID("a1")
	c, _ := s.GetUserByID("c1")
	return s, a, c
}

func TestCallLifecycleAndTenantIsolation(t *testing.T) {
	s, a, c := callTestStore(t)
	call, err := s.CreateCall(a, "outbound", "+7 900 123-45-67", c.ID, "ticket1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.CreateCall(a, "outbound", "123", "c2", ""); err == nil {
		t.Fatal("accepted foreign client")
	}
	if _, err = s.CreateCall(a, "outbound", "123", "", "ticket2"); err == nil {
		t.Fatal("accepted foreign ticket")
	}
	if _, err = s.CreateCall(c, "outbound", "123", "", ""); err == nil {
		t.Fatal("client initiated staff call")
	}
	other, _ := s.GetUserByID("a2")
	if err = s.UpdateCall(other, call.ID, "answered"); err == nil {
		t.Fatal("other agent changed call")
	}
	if err = s.UpdateCall(a, call.ID, "answered"); err != nil {
		t.Fatal(err)
	}
	if err = s.UpdateCall(a, call.ID, "completed"); err != nil {
		t.Fatal(err)
	}
	if err = s.UpdateCall(a, call.ID, "answered"); err != nil {
		t.Fatal(err)
	}
	logs, err := s.ListCalls(a, c.ID, "ticket1")
	if err != nil || len(logs) != 1 {
		t.Fatalf("logs: %v %v", logs, err)
	}
	if logs[0].Status != "completed" || logs[0].AnsweredAt == "" || logs[0].EndedAt == "" {
		t.Fatal("invalid lifecycle", logs[0])
	}
	foreign, _ := s.GetUserByID("a3")
	logs, err = s.ListCalls(foreign, "", "")
	if err != nil || len(logs) != 0 {
		t.Fatal("foreign tenant saw calls")
	}
	if err = s.LinkCallTicket(a, call.ID, "ticket2"); err == nil {
		t.Fatal("linked foreign ticket")
	}
}

func TestMattermostLinkCodeOneTimeTenantBound(t *testing.T) {
	s, a, _ := callTestStore(t)
	code, err := s.MattermostCode(a)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.ConsumeMattermostCode("t2", "mm-user", code); err == nil {
		t.Fatal("cross-tenant code accepted")
	}
	if err = s.ConsumeMattermostCode("t1", "mm-user", code); err != nil {
		t.Fatal(err)
	}
	if err = s.ConsumeMattermostCode("t1", "other", code); err == nil {
		t.Fatal("code replay accepted")
	}
	u, err := s.MattermostUser("t1", "mm-user")
	if err != nil || u.ID != a.ID {
		t.Fatal("wrong link")
	}
	if _, err = s.MattermostUser("t2", "mm-user"); err == nil {
		t.Fatal("foreign link exposed")
	}
	if err = s.UnlinkMattermost("t1", "mm-user"); err != nil {
		t.Fatal(err)
	}
	if _, err = s.MattermostUser("t1", "mm-user"); err == nil {
		t.Fatal("unlink failed")
	}
}
