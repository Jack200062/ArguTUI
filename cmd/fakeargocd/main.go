// Command fakeargocd runs an in-memory Argo CD API server for demos and
// performance testing of ArguTUI.
package main

import (
	"flag"
	"log"
	"net/http"
	"time"

	"github.com/Jack200062/ArguTUI/v2/internal/fake"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:8088", "listen address")
	apps := flag.Int("apps", 2000, "number of applications")
	res := flag.Int("resources", 40, "resources (tree nodes) per application")
	big := flag.Int("big", 20000, "nodes of the extra application 'big-app' (0 disables)")
	churn := flag.Duration("churn", 200*time.Millisecond, "interval of random application updates (0 disables)")
	token := flag.String("token", "", "required bearer token")
	flag.Parse()
	cfg := fake.Config{Apps: *apps, ResourcesPerApp: *res, ChurnInterval: *churn, Token: *token,
		Projects: 12, Username: "admin", Password: "admin"}
	if *big > 0 {
		cfg.BigApp, cfg.BigAppResources = "big-app", *big
	}
	start := time.Now()
	srv := fake.New(cfg)
	log.Printf("generated %d apps in %v, listening on http://%s", srv.AppCount(), time.Since(start), *addr)
	log.Fatal(http.ListenAndServe(*addr, srv))
}
