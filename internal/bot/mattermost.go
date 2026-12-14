package bot

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/gorilla/websocket"
	"github.com/rkislov/pomogayka/internal/db"
	"github.com/rkislov/pomogayka/internal/models"
)

type MattermostBot struct {
	baseURL  string
	token    string
	tenantID string
	botID    string
	store    *db.Store
	client   *http.Client
}

func NewMattermost(server, token, tenantSlug string, store *db.Store) (*MattermostBot, error) {
	u, e := url.Parse(strings.TrimRight(server, "/"))
	if e != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return nil, fmt.Errorf("invalid Mattermost URL")
	}
	tenant, e := store.GetTenantBySlug(tenantSlug)
	if e != nil || !tenant.IsActive {
		return nil, fmt.Errorf("Mattermost tenant not found")
	}
	b := &MattermostBot{baseURL: u.String(), token: token, tenantID: tenant.ID, store: store, client: &http.Client{Timeout: 15 * time.Second}}
	var me struct {
		ID string `json:"id"`
	}
	if e = b.api("GET", "/users/me", nil, &me); e != nil {
		return nil, e
	}
	b.botID = me.ID
	return b, nil
}

func (b *MattermostBot) api(method, path string, body, out any) error {
	var data io.Reader
	if body != nil {
		v, e := json.Marshal(body)
		if e != nil {
			return e
		}
		data = bytes.NewReader(v)
	}
	req, e := http.NewRequest(method, b.baseURL+"/api/v4"+path, data)
	if e != nil {
		return e
	}
	req.Header.Set("Authorization", "Bearer "+b.token)
	req.Header.Set("Content-Type", "application/json")
	res, e := b.client.Do(req)
	if e != nil {
		return e
	}
	defer res.Body.Close()
	if res.StatusCode >= 300 {
		return fmt.Errorf("Mattermost %s: HTTP %d", path, res.StatusCode)
	}
	if out != nil {
		return json.NewDecoder(io.LimitReader(res.Body, 2<<20)).Decode(out)
	}
	return nil
}
func (b *MattermostBot) reply(channel, text string) {
	if e := b.api("POST", "/posts", map[string]string{"channel_id": channel, "message": text}, nil); e != nil {
		log.Printf("mattermost reply: %v", e)
	}
}
func (b *MattermostBot) NotifyTicketAuthor(t *models.Ticket, text string) {
	if t == nil || t.TenantID != b.tenantID {
		return
	}
	id, e := b.store.MattermostID(t.TenantID, t.AuthorID)
	if e != nil {
		return
	}
	var ch struct {
		ID string `json:"id"`
	}
	if e = b.api("POST", "/channels/direct", []string{b.botID, id}, &ch); e != nil {
		log.Printf("mattermost DM: %v", e)
		return
	}
	b.reply(ch.ID, "Заявка #"+t.Number+"\n\n"+text)
}
func (b *MattermostBot) Start() {
	for {
		e := b.listen()
		log.Printf("mattermost connection: %v; reconnecting", e)
		time.Sleep(5 * time.Second)
	}
}
func (b *MattermostBot) listen() error {
	u, _ := url.Parse(b.baseURL)
	if u.Scheme == "https" {
		u.Scheme = "wss"
	} else {
		u.Scheme = "ws"
	}
	u.Path = strings.TrimRight(u.Path, "/") + "/api/v4/websocket"
	ws, _, e := websocket.DefaultDialer.Dial(u.String(), nil)
	if e != nil {
		return e
	}
	defer ws.Close()
	ws.SetReadLimit(2 << 20)
	if e = ws.WriteJSON(map[string]any{"seq": 1, "action": "authentication_challenge", "data": map[string]string{"token": b.token}}); e != nil {
		return e
	}
	for {
		var event struct {
			Event string `json:"event"`
			Data  struct {
				Post        string `json:"post"`
				ChannelType string `json:"channel_type"`
			} `json:"data"`
		}
		if e = ws.ReadJSON(&event); e != nil {
			return e
		}
		if event.Event != "posted" || event.Data.ChannelType != "D" {
			continue
		}
		var post struct {
			ID        string `json:"id"`
			UserID    string `json:"user_id"`
			ChannelID string `json:"channel_id"`
			Message   string `json:"message"`
			Type      string `json:"type"`
		}
		if json.Unmarshal([]byte(event.Data.Post), &post) != nil || post.UserID == b.botID || post.Type != "" {
			continue
		}
		// Commands use !prefix because Mattermost reserves slash commands.
		b.reply(post.ChannelID, b.command(post.UserID, post.Message))
	}
}
func (b *MattermostBot) command(sender, text string) string {
	text = strings.TrimSpace(text)
	fields := strings.Fields(text)
	if len(fields) == 0 {
		return "Напишите !help"
	}
	cmd := strings.ToLower(fields[0])
	args := strings.TrimSpace(strings.TrimPrefix(text, fields[0]))
	if cmd == "!help" || cmd == "!start" {
		return "Помогайка\n\n!link КОД — код из портала, раздел Mattermost\n!unlink — отвязать аккаунт\n!new Тема | Описание\n!list — заявки\n!ticket P-00001 — карточка и переписка\n!comment P-00001 Текст\n!take P-00001 — взять в работу (агент)\n!close P-00001 — закрыть заявку"
	}
	if cmd == "!link" {
		if e := b.store.ConsumeMattermostCode(b.tenantID, sender, args); e != nil {
			return e.Error()
		}
		return "Аккаунт привязан. Напишите !help"
	}
	u, e := b.store.MattermostUser(b.tenantID, sender)
	if e != nil {
		return "Привяжите аккаунт: получите код в портале → Mattermost, затем !link КОД"
	}
	if cmd == "!unlink" {
		if e = b.store.UnlinkMattermost(b.tenantID, sender); e != nil {
			return "Не удалось отвязать"
		}
		return "Аккаунт отвязан"
	}
	if cmd == "!new" {
		title, body := parseTicketText(args)
		if len([]rune(title)) < 3 || len([]rune(body)) < 3 {
			return "Формат: !new Тема | Описание (от 3 символов)"
		}
		t, e := b.store.CreateTicket(u.TenantID, title, body, models.PriorityMedium, u.ID, nil)
		if e != nil {
			return "Не удалось создать заявку"
		}
		return "Создана заявка #" + t.Number
	}
	if cmd == "!list" {
		list, e := b.store.ListTickets(db.TicketFilter{User: u})
		if e != nil {
			return "Не удалось загрузить заявки"
		}
		if len(list) > 15 {
			list = list[:15]
		}
		out := "Заявки:\n"
		for _, t := range list {
			out += fmt.Sprintf("#%s · %s · %s\n", t.Number, t.Title, t.Status.Label())
		}
		return out
	}
	parts := strings.SplitN(args, " ", 2)
	t, e := b.store.TenantTicket(u.TenantID, strings.TrimPrefix(parts[0], "#"))
	if e != nil || !models.CanAccessTicket(u, t) {
		return "Заявка не найдена или нет доступа"
	}
	switch cmd {
	case "!ticket":
		out := fmt.Sprintf("#%s %s\n%s\n\n%s", t.Number, t.Title, t.Status.Label(), t.Description)
		comments, _ := b.store.ListComments(t.ID, false)
		if len(comments) > 5 {
			comments = comments[len(comments)-5:]
		}
		for _, c := range comments {
			out += "\n\n" + c.Author.FullName + ": " + c.Body
		}
		if len([]rune(out)) > 10000 {
			out = string([]rune(out)[:10000]) + "…"
		}
		return out
	case "!comment":
		if len(parts) < 2 || strings.TrimSpace(parts[1]) == "" {
			return "Формат: !comment P-00001 Текст"
		}
		if _, e = b.store.AddComment(t.ID, u.ID, parts[1], false); e != nil {
			return "Не удалось отправить ответ"
		}
		if u.ID != t.AuthorID {
			b.NotifyTicketAuthor(t, parts[1])
		}
		return "Ответ добавлен"
	case "!take":
		if !u.Role.IsStaff() {
			return "Доступно специалистам"
		}
		if e = b.store.AssignTicket(t.ID, u.ID); e != nil {
			return "Не удалось назначить"
		}
		return "Заявка взята в работу"
	case "!close":
		if e = b.store.UpdateTicketStatus(t.ID, models.StatusClosed, nil); e != nil {
			return "Не удалось закрыть"
		}
		return "Заявка закрыта"
	}
	return "Неизвестная команда. !help"
}
