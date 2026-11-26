// Package apiserver là trigger của luồng API: HTTP server gin, route khai báo ở routes/.
//
// Mở cổng ngay trong OnStart (cổng bận thì service không khởi động), phục vụ ở goroutine riêng; server chết
// ngoài ý muốn thì tắt cả service để orchestrator khởi động lại. Khi tắt: chờ request dở xong.
package apiserver

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"go.uber.org/fx"

	"coldboy/configs"
	"coldboy/middlewares"
	"coldboy/routes"
)

// Module gắn HTTP server vào vòng đời fx khi api.enabled bật.
var Module = fx.Module("apiserver", fx.Invoke(register))

// Params là phụ thuộc của API server.
type Params struct {
	fx.In
	Config   configs.Config
	Log      *slog.Logger
	LC       fx.Lifecycle
	Shutdown fx.Shutdowner
	Handlers routes.Handlers
}

func register(p Params) {
	log := p.Log.With("component", "apiserver")
	if !p.Config.API.Enabled {
		log.Info("API flow disabled (api.enabled: false)")
		return
	}
	engine := gin.New()
	engine.Use(gin.Recovery(), middlewares.AccessLog(log))
	routes.Register(engine, p.Handlers, routes.Options{
		Swagger:   p.Config.API.Swagger,
		AdminAuth: []gin.HandlerFunc{middlewares.AdminBasicAuth(p.Config.API.AdminAPIKey)},
	})

	srv := &http.Server{
		Addr:              p.Config.API.Addr,
		Handler:           engine,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}
	p.LC.Append(fx.Hook{
		OnStart: func(ctx context.Context) error {
			ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", srv.Addr)
			if err != nil {
				return err
			}
			log.Info("HTTP listening", "addr", ln.Addr().String(), "swagger", p.Config.API.Swagger)
			go func() {
				if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
					log.Error("HTTP server stopped unexpectedly", "err", err)
					_ = p.Shutdown.Shutdown(fx.ExitCode(1))
				}
			}()
			return nil
		},
		OnStop: func(ctx context.Context) error {
			log.Info("HTTP shutting down, waiting for in-flight requests")
			return srv.Shutdown(ctx)
		},
	})
}
