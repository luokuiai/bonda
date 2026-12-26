package main

import (
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/caddyserver/caddy/v2"
	"github.com/luokuiai/bonda/internal/gateway"
)

func routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	return http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		if gateway.AmbiguousPath(request.URL) {
			response.WriteHeader(http.StatusBadRequest)
			return
		}
		mux.ServeHTTP(response, request)
	})
}

func main() {
	addr := flag.String("listen", "127.0.0.1:8080", "HTTP listen address")
	config := flag.String("config", "", "Bonda YAML file (health checks only when omitted)")
	flag.Parse()
	if *config != "" {
		stop := make(chan os.Signal, 1)
		signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
		if err := gateway.Start(*addr, *config); err != nil {
			log.Fatal(err)
		}
		<-stop
		if err := caddy.Stop(); err != nil {
			log.Fatal(err)
		}
		return
	}
	server := &http.Server{
		Addr:              *addr,
		Handler:           routes(),
		ReadHeaderTimeout: 5 * time.Second,
	}
	log.Printf("Bonda development server on %s", server.Addr)
	log.Fatal(server.ListenAndServe())
}
