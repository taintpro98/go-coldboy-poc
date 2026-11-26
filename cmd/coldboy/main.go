// Command coldboy là service archive ColdBoy. Một instance chạy ba luồng độc lập:
//
//   - API (internal/trigger/apiserver): HTTP gin, nhận tra cứu và đăng ký webhook.
//   - Lịch dump (scheduler.DumpModule): chạy dump theo cron, archive Oracle lên NAS.
//   - Lịch lookup (scheduler.LookupModule): worker xử lý yêu cầu PENDING, gửi webhook.
//
// Mỗi luồng bật/tắt riêng (api.enabled, dump.enabled, lookup.enabled); luồng này lỗi
// không làm dừng luồng khác, trừ khi HTTP server chết thì cả tiến trình thoát mã 1 để orchestrator khởi động
// lại. Dừng bằng SIGINT/SIGTERM: API chờ request dở, lượt lịch đang chạy nhận ctx huỷ, tối đa stopTimeout.
// Cấu hình: file YAML configs/config.yml (đổi đường dẫn bằng COLDBOY_CONFIG), đọc bởi package configs.
//
//	@title			ColdBoy API
//	@version		1.0
//	@description	Archive service cho dữ liệu giao dịch lạnh: tra cứu theo key + ngày, kết quả async qua webhook.
//	@BasePath		/
//	@securityDefinitions.basic	AdminBasicAuth
//	@description	API admin: HTTP Basic, username "admin", password là API key (api.admin_api_key).
//
//go:generate go tool swag init --generalInfo main.go --dir ./,../../internal/httpapi,../../internal/dtos --output ../../swagger --outputTypes go,json,yaml
package main

import (
	"log/slog"
	"os"
	"time"

	"go.uber.org/fx"
	"go.uber.org/fx/fxevent"

	"coldboy/configs"
	"coldboy/internal/archive"
	"coldboy/internal/database"
	"coldboy/internal/dump"
	"coldboy/internal/httpapi"
	"coldboy/internal/lookup"
	"coldboy/internal/source"
	"coldboy/internal/trigger/apiserver"
	"coldboy/internal/trigger/scheduler"
	"coldboy/routes"
	_ "coldboy/swagger" // đăng ký spec Swagger đã sinh
)

// stopTimeout là thời gian tối đa để tắt êm mọi luồng.
const stopTimeout = 30 * time.Second

func main() {
	fx.New(options()...).Run()
}

// options ghép toàn bộ service; tách ra để test kiểm đồ thị phụ thuộc (fx.ValidateApp).
func options() []fx.Option {
	return []fx.Option{
		fx.StopTimeout(stopTimeout),
		fx.WithLogger(func(log *slog.Logger) fxevent.Logger {
			return &fxevent.SlogLogger{Logger: log.With("component", "fx")}
		}),
		fx.Provide(newLogger, configs.LoadDefault),

		// Hạ tầng dùng chung, chỉ được tạo khi có thành phần cần: *sql.DB, archive RocksDB (Store, *Reader).
		database.Module,
		archive.Module,

		// Nghiệp vụ.
		source.Module,
		dump.Module,
		lookup.Module,
		fx.Provide(fx.Annotate(httpapi.NewHandler, fx.As(new(routes.Handlers)))),

		// Các luồng độc lập, mỗi luồng một trigger.
		apiserver.Module,       // luồng 1: HTTP API
		scheduler.DumpModule,   // luồng 2: lịch dump
		scheduler.LookupModule, // luồng 3: lịch worker tra cứu
	}
}

func newLogger() *slog.Logger {
	log := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	slog.SetDefault(log)
	return log
}
