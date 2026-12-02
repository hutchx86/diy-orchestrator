// Command diyorchestrator polls the diy-* device daemons over the uniform
// read-only info API and serves the Fleet view.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/hutchx86/diy-orchestrator/internal/config"
	"github.com/hutchx86/diy-orchestrator/internal/mock"
	"github.com/hutchx86/diy-orchestrator/internal/poll"
	"github.com/hutchx86/diy-orchestrator/internal/web"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	var (
		configPath = flag.String("config", "/etc/diy-orchestrator/targets.json", "path to the target document")
		listen     = flag.String("listen", "127.0.0.1:8095", "web listen address")
		pollEvery  = flag.Duration("poll", 0, "poll interval override (0 uses the config value)")
		mockMode   = flag.Bool("mock", false, "serve synthetic devices for UI development, no network")
	)
	flag.Parse()

	cfg, err := loadConfig(*configPath, *mockMode)
	if err != nil {
		return err
	}
	if *pollEvery > 0 {
		cfg.PollIntervalSeconds = int((*pollEvery) / time.Second)
	}
	interval := cfg.Interval()

	var src poll.Source = poll.HTTPSource{Timeout: 10 * time.Second}
	if *mockMode {
		src = &mock.Source{}
	}

	p := poll.New(cfg, src)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if *mockMode {
		for i := 0; i < poll.MaxHistory; i++ {
			p.PollOnce(ctx)
		}
	}

	srv, err := web.New(p, interval)
	if err != nil {
		return err
	}

	go p.Run(ctx, interval)

	httpSrv := &http.Server{
		Addr:              *listen,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
	}
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = httpSrv.Shutdown(shutdownCtx)
	}()

	log.Printf("diy-orchestrator: %d targets, polling %s, listening on %s", len(cfg.Targets), interval, *listen)
	if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func loadConfig(path string, mockMode bool) (*config.Config, error) {
	if mockMode {
		return &config.Config{
			Schema:              config.SchemaV1,
			PollIntervalSeconds: 15,
			Targets: []config.Target{
				{Name: "demo-hub", Kind: "diy-sdwan", URL: "http://mock.invalid/sdwan"},
				{Name: "demo-key", Kind: "diy-key", URL: "http://mock.invalid/key"},
				{Name: "demo-port", Kind: "diy-port", URL: "http://mock.invalid/port"},
			},
		}, nil
	}

	cfg, err := config.Load(path)
	if err != nil {
		return nil, err
	}
	for _, t := range cfg.Targets {
		if t.TokenEnv == "" {
			log.Printf("warning: target %q has no token_env, requests will be unauthenticated", t.Name)
			continue
		}
		if t.Token() == "" {
			return nil, fmt.Errorf("target %q: token_env %q is not set", t.Name, t.TokenEnv)
		}
	}
	return cfg, nil
}
