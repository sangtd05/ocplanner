package planner

import (
	"fmt"
	"net/http"

	"github.com/emersion/go-webdav/caldav"
	"github.com/emersion/go-webdav/carddav"

	"github.com/sangtd05/planner/internal/store"
)

func NewMux(st *store.Store, auth *Authenticator) http.Handler {
	cal := &calBackend{store: st}
	card := &cardBackend{store: st}
	calHandler := &davServer{
		store:   st,
		kind:    store.KindCalendar,
		handler: &caldav.Handler{Prefix: calPrefix, Backend: cal},
	}
	cardHandler := &davServer{
		store:   st,
		kind:    store.KindAddressbook,
		handler: &carddav.Handler{Prefix: cardPrefix, Backend: card},
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /ping", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintln(w, "Pong!")
	})
	mux.HandleFunc("/.well-known/caldav", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, calPrefix+"/", http.StatusMovedPermanently)
	})
	mux.HandleFunc("/.well-known/carddav", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, cardPrefix+"/", http.StatusMovedPermanently)
	})
	mux.Handle(calPrefix+"/_tasks/query", auth.middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		handleTaskQuery(st, w, r)
	})))
	mux.Handle(calPrefix+"/", auth.middleware(calHandler))
	mux.Handle(cardPrefix+"/", auth.middleware(cardHandler))
	return mux
}
