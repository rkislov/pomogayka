package db

import (
	"fmt"
	"github.com/google/uuid"
	"github.com/rkislov/pomogayka/internal/models"
	"time"
)

type CallLog struct {
	ID              string
	TenantID        string
	AgentID         string
	ClientID        string
	TicketID        string
	Direction       string
	Phone           string
	Status          string
	StartedAt       string
	AnsweredAt      string
	EndedAt         string
	DurationSeconds int
	AgentName       string
	ClientName      string
	TicketNumber    string
}

func (s *Store) CreateCall(user *models.User, direction, phone, clientID, ticketID string) (*CallLog, error) {
	if user == nil || !user.Role.IsStaff() {
		return nil, fmt.Errorf("forbidden")
	}
	if direction != "inbound" && direction != "outbound" {
		return nil, fmt.Errorf("invalid direction")
	}
	phone = NormalizePhone(phone)
	if phone == "" {
		return nil, fmt.Errorf("phone required")
	}
	if clientID != "" {
		u, e := s.GetUserByID(clientID)
		if e != nil || u.TenantID != user.TenantID || u.Role != models.RoleClient {
			return nil, fmt.Errorf("invalid client")
		}
	}
	if ticketID != "" {
		t, e := s.GetTicket(ticketID)
		if e != nil || !models.CanAccessTicket(user, t) {
			return nil, fmt.Errorf("invalid ticket")
		}
		if clientID != "" && t.AuthorID != clientID {
			return nil, fmt.Errorf("ticket belongs to another client")
		}
		if clientID == "" {
			clientID = t.AuthorID
		}
	}
	c := &CallLog{ID: uuid.NewString(), TenantID: user.TenantID, AgentID: user.ID, ClientID: clientID, TicketID: ticketID, Direction: direction, Phone: phone, Status: "ringing", StartedAt: time.Now().UTC().Format(time.RFC3339)}
	_, e := s.DB.Exec(`INSERT INTO call_logs(id,tenant_id,agent_id,client_id,ticket_id,direction,phone,status,started_at) VALUES(?,?,?,NULLIF(?,''),NULLIF(?,''),?,?,?,?)`, c.ID, c.TenantID, c.AgentID, c.ClientID, c.TicketID, c.Direction, c.Phone, c.Status, c.StartedAt)
	return c, e
}

func (s *Store) UpdateCall(user *models.User, id, status string) error {
	if user == nil || !user.Role.IsStaff() {
		return fmt.Errorf("forbidden")
	}
	tx, e := s.DB.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	q := `SELECT status,COALESCE(answered_at,'') FROM call_logs WHERE id=? AND tenant_id=? AND agent_id=?`
	if s.DB.Dialect == DialectPostgres {
		q += ` FOR UPDATE`
	}
	var old, answer string
	if e = tx.QueryRow(q, id, user.TenantID, user.ID).Scan(&old, &answer); e != nil {
		return e
	}
	if old != "ringing" && old != "answered" {
		return tx.Commit()
	}
	now := time.Now().UTC()
	stamp := now.Format(time.RFC3339)
	if status == "answered" {
		if old == "ringing" {
			_, e = tx.Exec(`UPDATE call_logs SET status='answered',answered_at=? WHERE id=?`, stamp, id)
		}
	} else {
		switch status {
		case "completed", "missed", "rejected", "failed", "cancelled":
		default:
			return fmt.Errorf("invalid status")
		}
		duration := 0
		if answer != "" {
			at, _ := time.Parse(time.RFC3339, answer)
			duration = int(now.Sub(at).Seconds())
			if duration < 0 {
				duration = 0
			}
			status = "completed"
		} else if status == "completed" {
			status = "missed"
		}
		_, e = tx.Exec(`UPDATE call_logs SET status=?,ended_at=?,duration_seconds=? WHERE id=?`, status, stamp, duration, id)
	}
	if e != nil {
		return e
	}
	return tx.Commit()
}

func (s *Store) LinkCallTicket(user *models.User, id, ticketID string) error {
	if user == nil || !user.Role.IsStaff() {
		return fmt.Errorf("forbidden")
	}
	t, e := s.GetTicket(ticketID)
	if e != nil || !models.CanAccessTicket(user, t) {
		return fmt.Errorf("invalid ticket")
	}
	result, e := s.DB.Exec(`UPDATE call_logs SET ticket_id=?,client_id=? WHERE id=? AND tenant_id=? AND agent_id=? AND (client_id IS NULL OR client_id=?)`, t.ID, t.AuthorID, id, user.TenantID, user.ID, t.AuthorID)
	if e != nil {
		return e
	}
	n, e := result.RowsAffected()
	if e != nil {
		return e
	}
	if n != 1 {
		return fmt.Errorf("call not found or client mismatch")
	}
	return nil
}

func (s *Store) ListCalls(user *models.User, clientID, ticketID string) ([]CallLog, error) {
	if user == nil || !user.Role.IsStaff() {
		return nil, fmt.Errorf("forbidden")
	}
	q := `SELECT c.id,c.tenant_id,c.agent_id,COALESCE(c.client_id,''),COALESCE(c.ticket_id,''),c.direction,c.phone,c.status,c.started_at,COALESCE(c.answered_at,''),COALESCE(c.ended_at,''),c.duration_seconds,a.full_name,COALESCE(u.full_name,''),COALESCE(t.number,'') FROM call_logs c JOIN users a ON a.id=c.agent_id LEFT JOIN users u ON u.id=c.client_id LEFT JOIN tickets t ON t.id=c.ticket_id WHERE c.tenant_id=?`
	args := []any{user.TenantID}
	if clientID != "" {
		q += ` AND c.client_id=?`
		args = append(args, clientID)
	}
	if ticketID != "" {
		q += ` AND c.ticket_id=?`
		args = append(args, ticketID)
	}
	q += ` ORDER BY c.started_at DESC LIMIT 200`
	rows, e := s.DB.Query(q, args...)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []CallLog{}
	for rows.Next() {
		var c CallLog
		if e = rows.Scan(&c.ID, &c.TenantID, &c.AgentID, &c.ClientID, &c.TicketID, &c.Direction, &c.Phone, &c.Status, &c.StartedAt, &c.AnsweredAt, &c.EndedAt, &c.DurationSeconds, &c.AgentName, &c.ClientName, &c.TicketNumber); e != nil {
			return nil, e
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) ValidateCallTicketAuthor(user *models.User, id, authorID string) error {
	if user == nil || !user.Role.IsStaff() {
		return fmt.Errorf("forbidden")
	}
	var n int
	err := s.DB.QueryRow(`SELECT COUNT(*) FROM call_logs WHERE id=? AND tenant_id=? AND agent_id=? AND (client_id IS NULL OR client_id=?)`, id, user.TenantID, user.ID, authorID).Scan(&n)
	if err != nil {
		return err
	}
	if n != 1 {
		return fmt.Errorf("call not found or client mismatch")
	}
	return nil
}
