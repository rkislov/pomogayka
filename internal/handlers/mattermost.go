package handlers

import (
	"github.com/rkislov/pomogayka/internal/middleware"
	"net/http"
)

func (a *App) Mattermost(w http.ResponseWriter, r *http.Request) {
	data := pageData{"Title": "Mattermost"}
	if r.Method == "POST" {
		code, e := a.Store.MattermostCode(middleware.UserFromContext(r.Context()))
		if e != nil {
			http.Error(w, "Не удалось создать код", 500)
			return
		}
		data["Code"] = code
	}
	w.Header().Set("Cache-Control", "no-store")
	a.Render.Render(w, r, "pages/mattermost.html", data)
}
