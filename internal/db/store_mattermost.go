package db

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"github.com/rkislov/pomogayka/internal/models"
	"time"
)

func (s *Store) MattermostCode(u *models.User) (string, error) {
	b := make([]byte, 24)
	if _, e := rand.Read(b); e != nil {
		return "", e
	}
	code := hex.EncodeToString(b)
	h := sha256.Sum256([]byte(code))
	_, e := s.DB.Exec(`INSERT INTO mattermost_link_codes(code_hash,tenant_id,user_id,expires_at) VALUES(?,?,?,?)`, hex.EncodeToString(h[:]), u.TenantID, u.ID, time.Now().UTC().Add(10*time.Minute).Format(time.RFC3339))
	return code, e
}
func (s *Store) ConsumeMattermostCode(tenantID, mmID, code string) error {
	h := sha256.Sum256([]byte(code))
	tx, e := s.DB.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	var userID string
	e = tx.QueryRow(`DELETE FROM mattermost_link_codes WHERE code_hash=? AND tenant_id=? AND expires_at>? RETURNING user_id`, hex.EncodeToString(h[:]), tenantID, time.Now().UTC().Format(time.RFC3339)).Scan(&userID)
	if e != nil {
		return fmt.Errorf("код неверен или истёк")
	}
	_, e = tx.Exec(`DELETE FROM mattermost_links WHERE tenant_id=? AND (user_id=? OR mattermost_user_id=?)`, tenantID, userID, mmID)
	if e != nil {
		return e
	}
	_, e = tx.Exec(`INSERT INTO mattermost_links(tenant_id,user_id,mattermost_user_id) VALUES(?,?,?)`, tenantID, userID, mmID)
	if e != nil {
		return e
	}
	return tx.Commit()
}
func (s *Store) MattermostUser(tenantID, mmID string) (*models.User, error) {
	var id string
	e := s.DB.QueryRow(`SELECT user_id FROM mattermost_links WHERE tenant_id=? AND mattermost_user_id=?`, tenantID, mmID).Scan(&id)
	if e != nil {
		return nil, e
	}
	u, e := s.GetUserByID(id)
	if e != nil {
		return nil, e
	}
	if !u.IsActive || u.TenantID != tenantID {
		return nil, fmt.Errorf("forbidden")
	}
	return u, nil
}
func (s *Store) MattermostID(tenantID, userID string) (string, error) {
	var id string
	e := s.DB.QueryRow(`SELECT mattermost_user_id FROM mattermost_links WHERE tenant_id=? AND user_id=?`, tenantID, userID).Scan(&id)
	return id, e
}
func (s *Store) UnlinkMattermost(tenantID, mmID string) error {
	_, e := s.DB.Exec(`DELETE FROM mattermost_links WHERE tenant_id=? AND mattermost_user_id=?`, tenantID, mmID)
	return e
}
func (s *Store) TenantTicket(tenantID, number string) (*models.Ticket, error) {
	var id string
	e := s.DB.QueryRow(`SELECT id FROM tickets WHERE tenant_id=? AND number=?`, tenantID, number).Scan(&id)
	if e != nil {
		return nil, e
	}
	return s.GetTicket(id)
}
