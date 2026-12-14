package handlers

import (
	"github.com/go-chi/chi/v5"
	"github.com/rkislov/pomogayka/internal/db"
	"github.com/rkislov/pomogayka/internal/middleware"
	"net/http"
	"strings"
)

func (a *App) Calls(w http.ResponseWriter, r *http.Request) {
	user := middleware.UserFromContext(r.Context())
	calls, e := a.Store.ListCalls(user, r.URL.Query().Get("client_id"), r.URL.Query().Get("ticket_id"))
	if e != nil {
		http.Error(w, "Не удалось загрузить звонки", 500)
		return
	}
	tickets, e := a.Store.ListTickets(db.TicketFilter{User: user})
	if e != nil {
		http.Error(w, "Не удалось загрузить заявки", 500)
		return
	}
	a.Render.Render(w, r, "pages/calls.html", pageData{"Title": "История звонков", "Calls": calls, "Tickets": tickets})
}
func (a *App) APICallCreate(w http.ResponseWriter, r *http.Request) {
	user := middleware.UserFromContext(r.Context())
	_ = r.ParseForm()
	clientID := r.FormValue("client_id")
	if clientID == "" {
		if u, e := a.Store.FindUserByPhone(user.TenantID, r.FormValue("phone")); e == nil {
			clientID = u.ID
		}
	}
	c, e := a.Store.CreateCall(user, r.FormValue("direction"), r.FormValue("phone"), clientID, r.FormValue("ticket_id"))
	if e != nil {
		writeJSON(w, 400, map[string]string{"error": e.Error()})
		return
	}
	writeJSON(w, 201, c)
}
func (a *App) APICallUpdate(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	e := a.Store.UpdateCall(middleware.UserFromContext(r.Context()), chi.URLParam(r, "id"), strings.TrimSpace(r.FormValue("status")))
	if e != nil {
		writeJSON(w, 400, map[string]string{"error": e.Error()})
		return
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}
func (a *App) APICallLink(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	e := a.Store.LinkCallTicket(middleware.UserFromContext(r.Context()), chi.URLParam(r, "id"), r.FormValue("ticket_id"))
	if e != nil {
		http.Error(w, e.Error(), 400)
		return
	}
	http.Redirect(w, r, "/calls", 303)
}
