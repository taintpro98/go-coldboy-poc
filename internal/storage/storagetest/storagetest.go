// Package storagetest là bộ test hợp đồng của storage.Store, chạy cho mọi biến thể (oracle, sqlite).
// Mỗi lần chạy dùng namespace ngẫu nhiên nên chạy lặp lại trên cùng một DB không đụng nhau.
package storagetest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"testing"
	"time"

	"coldboy/internal/storage"
)

// Run chạy toàn bộ hợp đồng trên s (DB đã migrate).
func Run(t *testing.T, s storage.Store) {
	ctx := context.Background()
	ns := fmt.Sprintf("test-%d", rand.Int64())
	now := time.Date(2025, 6, 10, 8, 30, 15, 123_000_000, time.UTC)
	day := time.Date(2025, 5, 1, 0, 0, 0, 0, time.UTC)

	t.Run("Ping", func(t *testing.T) {
		if err := s.Ping(ctx); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("Namespace", func(t *testing.T) {
		if _, err := s.GetNamespace(ctx, ns); !errors.Is(err, storage.ErrNotFound) {
			t.Fatalf("not created yet must be ErrNotFound, err=%v", err)
		}
		must(t, s.UpsertNamespace(ctx, storage.Namespace{Name: ns, Description: "v1", QueryLimitPerMonth: 3}, now))
		must(t, s.UpsertNamespace(ctx, storage.Namespace{Name: ns, Description: "mô tả v2", QueryLimitPerMonth: 5}, now))
		got, err := s.GetNamespace(ctx, ns)
		must(t, err)
		if got.Description != "mô tả v2" || got.QueryLimitPerMonth != 5 || !got.CreatedAt.Equal(now) {
			t.Fatalf("namespace: %+v", got)
		}
	})

	t.Run("Catalog", func(t *testing.T) {
		if _, err := s.GetArchive(ctx, ns, day); !errors.Is(err, storage.ErrNotFound) {
			t.Fatalf("missing must be ErrNotFound, err=%v", err)
		}
		a := storage.Archive{Namespace: ns, Date: day, Path: "/nas/x", Records: 10, Checksum: "abc  f\n",
			SizeBytes: 123, Status: "ARCHIVED", CreatedAt: now}
		must(t, s.InsertArchive(ctx, a))
		if err := s.InsertArchive(ctx, a); err == nil {
			t.Fatal("duplicate day must fail (primary key)")
		}
		must(t, s.InsertArchive(ctx, storage.Archive{Namespace: ns, Date: day.AddDate(0, 0, 2), Path: "/nas/y",
			Checksum: "x", Status: "ARCHIVED", CreatedAt: now}))
		got, err := s.GetArchive(ctx, ns, day)
		must(t, err)
		if got.Path != a.Path || got.Records != 10 || got.Checksum != a.Checksum || got.SizeBytes != 123 || !got.CreatedAt.Equal(now) {
			t.Fatalf("archive: %+v", got)
		}
		dates, err := s.ArchivedDates(ctx, ns, day.AddDate(0, 0, -1), day.AddDate(0, 0, 1))
		must(t, err)
		if !slices.EqualFunc(dates, []time.Time{day}, time.Time.Equal) {
			t.Fatalf("ArchivedDates: %v", dates)
		}
	})

	monthStart := time.Date(2025, 6, 1, 0, 0, 0, 0, time.UTC)
	var r1 storage.Request

	t.Run("SubmitLookup", func(t *testing.T) {
		if _, err := s.SubmitLookup(ctx, "khong-co-"+ns, day, []string{"A"}, monthStart, now); !errors.Is(err, storage.ErrNotFound) {
			t.Fatalf("unknown namespace must be ErrNotFound, err=%v", err)
		}
		got, err := s.SubmitLookup(ctx, ns, day, []string{"R1", "R2"}, monthStart, now)
		must(t, err)
		if len(got) != 2 || got[0].Key != "R1" || got[1].Key != "R2" || !got[0].New || got[0].Status != storage.StatusPending {
			t.Fatalf("first submit: %+v", got)
		}
		r1 = got[0]

		// Gửi lại R1 cùng một key mới: R1 không tạo dòng mới, không tính hạn mức.
		again, err := s.SubmitLookup(ctx, ns, day, []string{"R3", "R1"}, monthStart, now)
		must(t, err)
		if again[1].ID != r1.ID || again[1].New || !again[0].New {
			t.Fatalf("resubmit: %+v", again)
		}
		// Đã dùng 3/5: thêm 3 key mới vượt hạn mức, không ghi gì.
		if _, err := s.SubmitLookup(ctx, ns, day, []string{"R4", "R5", "R6"}, monthStart, now); !errors.Is(err, storage.ErrQuotaExceeded) {
			t.Fatalf("over quota must be ErrQuotaExceeded, err=%v", err)
		}
		// Yêu cầu tạo trước đầu tháng không tính vào hạn mức tháng này.
		nextMonth := now.Add(time.Millisecond)
		ok, err := s.SubmitLookup(ctx, ns, day, []string{"R4", "R5", "R6"}, nextMonth, now.Add(time.Second))
		must(t, err)
		if len(ok) != 3 {
			t.Fatalf("new month: %+v", ok)
		}
		// Cùng key khác ngày là yêu cầu khác.
		other, err := s.SubmitLookup(ctx, ns, day.AddDate(0, 0, 2), []string{"R1"}, nextMonth, now.Add(time.Second))
		must(t, err)
		if other[0].ID == r1.ID {
			t.Fatal("a different day must be a different request")
		}
	})

	t.Run("PendingAndDefer", func(t *testing.T) {
		due, err := s.DuePending(ctx, now.Add(time.Minute), 1000)
		must(t, err)
		mine := filter(due, ns)
		if len(mine) != 7 {
			t.Fatalf("want 7 PENDING, got %d", len(mine))
		}
		if mine[0].Key != "R1" || !mine[0].Date.Equal(day) {
			t.Fatalf("order: %+v", mine[0])
		}
		must(t, s.DeferRequest(ctx, r1.ID, 1, "read error", now.Add(time.Hour), now))
		due, err = s.DuePending(ctx, now.Add(time.Minute), 1000)
		must(t, err)
		if len(filter(due, ns)) != 6 {
			t.Fatal("deferred request must not be due")
		}
		got, err := s.GetRequest(ctx, r1.ID)
		must(t, err)
		if got.RetryCount != 1 || got.Error != "read error" || !got.NextAttemptAt.Equal(now.Add(time.Hour)) {
			t.Fatalf("after defer: %+v", got)
		}
	})

	var hook storage.Webhook
	t.Run("Webhook", func(t *testing.T) {
		if _, err := s.UpsertWebhook(ctx, "khong-co-"+ns, "https://x", true, now); !errors.Is(err, storage.ErrNotFound) {
			t.Fatalf("unknown namespace must be ErrNotFound, err=%v", err)
		}
		var err error
		hook, err = s.UpsertWebhook(ctx, ns, "https://client.example/a", true, now)
		must(t, err)
		again, err := s.UpsertWebhook(ctx, ns, "https://client.example/a", true, now.Add(time.Second))
		must(t, err)
		if again.ID != hook.ID {
			t.Fatal("re-registering the same URL must not create a new webhook")
		}
		off, err := s.UpsertWebhook(ctx, ns, "https://client.example/off", false, now)
		must(t, err)
		if off.Active {
			t.Fatal("webhook must be inactive")
		}
	})

	t.Run("CompleteAndDeliver", func(t *testing.T) {
		snap := json.RawMessage(`[{"ID":"1","AMOUNT":12.5,"NOTE":"chuyển tiền","EMPTY":null}]`)
		must(t, s.CompleteRequest(ctx, r1.ID, storage.StatusValidated, snap, "", now))
		// Chốt lần hai không làm gì (không còn PENDING), không tạo thêm lượt gửi.
		must(t, s.CompleteRequest(ctx, r1.ID, storage.StatusFailed, nil, "x", now))
		got, err := s.GetRequest(ctx, r1.ID)
		must(t, err)
		if got.Status != storage.StatusValidated || !jsonEqual(got.Snapshot, snap) || !got.NextAttemptAt.IsZero() {
			t.Fatalf("after complete: %+v snapshot=%s", got, got.Snapshot)
		}
		// Snapshot lớn (hơn giới hạn VARCHAR2) vẫn ghi được.
		big := json.RawMessage(`["` + repeat("x", 40000) + `"]`)
		due, _ := s.DuePending(ctx, now.Add(time.Minute), 1000)
		r2 := filter(due, ns)[0]
		must(t, s.CompleteRequest(ctx, r2.ID, storage.StatusValidated, big, "", now))
		if got, _ := s.GetRequest(ctx, r2.ID); len(got.Snapshot) != len(big) {
			t.Fatalf("large snapshot: %d bytes, want %d", len(got.Snapshot), len(big))
		}
		r3 := filter(due, ns)[1]
		must(t, s.CompleteRequest(ctx, r3.ID, storage.StatusFailed, nil, "NOT_FOUND", now))

		ds, err := s.DueDeliveries(ctx, now.Add(time.Second), 1000)
		must(t, err)
		var mine []storage.Delivery
		for _, d := range ds {
			if d.Request.Namespace == ns {
				mine = append(mine, d)
			}
		}
		// 3 yêu cầu đã chốt x 1 webhook đang bật (webhook tắt không nhận).
		if len(mine) != 3 {
			t.Fatalf("want 3 deliveries, got %d: %+v", len(mine), mine)
		}
		var d storage.Delivery
		for _, x := range mine {
			if x.RequestID == r1.ID {
				d = x
			}
		}
		if d.WebhookID != hook.ID || d.URL != hook.URL || d.Request.Key != "R1" || !jsonEqual(d.Request.Snapshot, snap) {
			t.Fatalf("delivery: %+v", d)
		}
		must(t, s.UpdateDelivery(ctx, d.RequestID, d.WebhookID, storage.DeliveryPending, 1, now.Add(time.Hour), "503", now))
		must(t, s.UpdateDelivery(ctx, mine[1].RequestID, mine[1].WebhookID, storage.DeliverySent, 1, now, "", now))
		ds, err = s.DueDeliveries(ctx, now.Add(time.Minute), 1000)
		must(t, err)
		left := 0
		for _, x := range ds {
			if x.Request.Namespace == ns {
				left++
			}
		}
		if left != 1 {
			t.Fatalf("after update %d deliveries due, want 1", left)
		}
	})

	t.Run("GetRequestNotFound", func(t *testing.T) {
		if _, err := s.GetRequest(ctx, "khong-co"); !errors.Is(err, storage.ErrNotFound) {
			t.Fatalf("err=%v", err)
		}
	})
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func filter(rs []storage.Request, ns string) []storage.Request {
	var out []storage.Request
	for _, r := range rs {
		if r.Namespace == ns {
			out = append(out, r)
		}
	}
	return out
}

func repeat(s string, n int) string {
	b := make([]byte, 0, len(s)*n)
	for range n {
		b = append(b, s...)
	}
	return string(b)
}

// jsonEqual so sánh theo nội dung (Oracle có thể chuẩn hoá khoảng trắng của JSON).
func jsonEqual(a, b json.RawMessage) bool {
	var x, y any
	if json.Unmarshal(a, &x) != nil || json.Unmarshal(b, &y) != nil {
		return false
	}
	ja, _ := json.Marshal(x)
	jb, _ := json.Marshal(y)
	return string(ja) == string(jb)
}
