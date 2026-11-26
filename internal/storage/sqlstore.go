package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
)

// Dialect là phần cú pháp khác nhau giữa các DB. SQL trong SQLStore viết với '?' và các hàm dưới đây.
type Dialect struct {
	Name string
	// Rebind đổi '?' sang cú pháp tham số của DB (Oracle: :1, :2...).
	Rebind func(query string) string
	// DateIn / TimeIn: biểu thức nhận một tham số chuỗi ngày "YYYY-MM-DD" / thời điểm (FormatTime).
	DateIn, TimeIn string
	// DateOut / TimeOut: biểu thức đọc cột ngày / thời điểm ra chuỗi cùng định dạng (%s là tên cột).
	DateOut, TimeOut string
	// FormatTime định dạng thời điểm UTC để truyền vào TimeIn.
	FormatTime func(time.Time) string
	// ForUpdate: hậu tố khoá dòng trong transaction ("" nếu transaction đã khoá cả DB).
	ForUpdate string
	// Limit trả hậu tố giới hạn số dòng.
	Limit func(n int) string
	// Clob bọc chuỗi dài để ghi vào cột CLOB/TEXT.
	Clob func(s string) any
}

// SQLStore cài đặt Store trên database/sql.
type SQLStore struct {
	db *sql.DB
	d  Dialect
}

// NewSQLStore tạo SQLStore. db phải đã chạy migration.
func NewSQLStore(db *sql.DB, d Dialect) *SQLStore { return &SQLStore{db: db, d: d} }

const (
	dateLayout = "2006-01-02"
	// maxErrorBytes: cột ERROR_MESSAGE / LAST_ERROR là VARCHAR2(500) byte.
	maxErrorBytes = 500
	// inChunk: số phần tử tối đa trong một IN (...) (Oracle giới hạn 1000).
	inChunk = 500
)

func (s *SQLStore) q(query string) string { return s.d.Rebind(query) }

func (s *SQLStore) dateIn() string { return s.d.DateIn }
func (s *SQLStore) timeIn() string { return s.d.TimeIn }
func (s *SQLStore) dateOut(col string) string {
	return fmt.Sprintf(s.d.DateOut, col)
}
func (s *SQLStore) timeOut(col string) string {
	return fmt.Sprintf(s.d.TimeOut, col)
}

func fmtDate(t time.Time) string               { return t.Format(dateLayout) }
func (s *SQLStore) fmtTime(t time.Time) string { return s.d.FormatTime(t.UTC()) }

// nullTime: thời điểm zero là NULL.
func (s *SQLStore) nullTime(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return s.fmtTime(t)
}

func parseDate(v string) (time.Time, error) { return time.Parse(dateLayout, v) }

// parseTime đọc chuỗi thời điểm do TimeOut trả (có hoặc không có hậu tố Z), coi là UTC.
func parseTime(v sql.NullString) (time.Time, error) {
	if !v.Valid || v.String == "" {
		return time.Time{}, nil
	}
	s := strings.TrimSuffix(v.String, "Z")
	return time.ParseInLocation("2006-01-02T15:04:05.999999999", s, time.UTC)
}

// truncate cắt chuỗi lỗi vừa cột VARCHAR2(500) byte, không cắt giữa ký tự UTF-8.
func truncate(s string) string {
	if len(s) <= maxErrorBytes {
		return s
	}
	s = s[:maxErrorBytes]
	for !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s
}

// hasJSON: SNAPSHOT NULL. Driver Oracle có thể trả CLOB NULL thành "" hợp lệ, nên chuỗi rỗng cũng là NULL.
func hasJSON(v sql.NullString) bool { return v.Valid && v.String != "" }

func nullString(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func (s *SQLStore) snapshotArg(v json.RawMessage) any {
	if v == nil {
		return nil
	}
	return s.d.Clob(string(v))
}

func newID() string { return uuid.Must(uuid.NewV7()).String() }

// Ping kiểm kết nối DB.
func (s *SQLStore) Ping(ctx context.Context) error { return s.db.PingContext(ctx) }

// ---- namespace ----

// UpsertNamespace tạo hoặc cập nhật namespace.
func (s *SQLStore) UpsertNamespace(ctx context.Context, ns Namespace, now time.Time) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, s.q(`UPDATE COLD_NAMESPACE SET DESCRIPTION = ?, QUERY_LIMIT_PER_MONTH = ?
			WHERE NAMESPACE = ?`), nullString(ns.Description), ns.QueryLimitPerMonth, ns.Name)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			return nil
		}
		_, err = tx.ExecContext(ctx, s.q(`INSERT INTO COLD_NAMESPACE (NAMESPACE, DESCRIPTION, QUERY_LIMIT_PER_MONTH, CREATED_AT)
			VALUES (?, ?, ?, `+s.timeIn()+`)`), ns.Name, nullString(ns.Description), ns.QueryLimitPerMonth, s.fmtTime(now))
		return err
	})
}

// GetNamespace trả namespace, ErrNotFound nếu không có.
func (s *SQLStore) GetNamespace(ctx context.Context, name string) (Namespace, error) {
	var ns Namespace
	var desc, created sql.NullString
	err := s.db.QueryRowContext(ctx, s.q(`SELECT NAMESPACE, DESCRIPTION, QUERY_LIMIT_PER_MONTH, `+s.timeOut("CREATED_AT")+`
		FROM COLD_NAMESPACE WHERE NAMESPACE = ?`), name).Scan(&ns.Name, &desc, &ns.QueryLimitPerMonth, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return ns, fmt.Errorf("namespace %q: %w", name, ErrNotFound)
	}
	if err != nil {
		return ns, err
	}
	ns.Description = desc.String
	ns.CreatedAt, err = parseTime(created)
	return ns, err
}

// ---- catalog ----

// ArchivedDates trả các ngày đã archive trong [from, to].
func (s *SQLStore) ArchivedDates(ctx context.Context, namespace string, from, to time.Time) ([]time.Time, error) {
	rows, err := s.db.QueryContext(ctx, s.q(`SELECT `+s.dateOut("ARCHIVE_DATE")+` FROM COLD_ARCHIVE
		WHERE NAMESPACE = ? AND ARCHIVE_DATE >= `+s.dateIn()+` AND ARCHIVE_DATE <= `+s.dateIn()+`
		ORDER BY ARCHIVE_DATE`), namespace, fmtDate(from), fmtDate(to))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []time.Time
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		d, err := parseDate(v)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// GetArchive trả catalog của một ngày, ErrNotFound nếu chưa archive.
func (s *SQLStore) GetArchive(ctx context.Context, namespace string, date time.Time) (Archive, error) {
	a := Archive{Namespace: namespace, Date: date}
	var created sql.NullString
	err := s.db.QueryRowContext(ctx, s.q(`SELECT ARCHIVE_PATH, RECORD_COUNT, CHECKSUM, ARCHIVE_SIZE_BYTES, ARCHIVE_STATUS, `+
		s.timeOut("CREATED_AT")+` FROM COLD_ARCHIVE WHERE NAMESPACE = ? AND ARCHIVE_DATE = `+s.dateIn()),
		namespace, fmtDate(date)).Scan(&a.Path, &a.Records, &a.Checksum, &a.SizeBytes, &a.Status, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return a, fmt.Errorf("archive %s %s: %w", namespace, fmtDate(date), ErrNotFound)
	}
	if err != nil {
		return a, err
	}
	a.CreatedAt, err = parseTime(created)
	return a, err
}

// InsertArchive ghi một dòng catalog.
func (s *SQLStore) InsertArchive(ctx context.Context, a Archive) error {
	if a.CreatedAt.IsZero() {
		a.CreatedAt = time.Now()
	}
	_, err := s.db.ExecContext(ctx, s.q(`INSERT INTO COLD_ARCHIVE
		(NAMESPACE, ARCHIVE_DATE, ARCHIVE_PATH, RECORD_COUNT, CHECKSUM, ARCHIVE_SIZE_BYTES, ARCHIVE_STATUS, CREATED_AT)
		VALUES (?, `+s.dateIn()+`, ?, ?, ?, ?, ?, `+s.timeIn()+`)`),
		a.Namespace, fmtDate(a.Date), a.Path, a.Records, a.Checksum, a.SizeBytes, a.Status, s.fmtTime(a.CreatedAt))
	return err
}

// ---- yêu cầu tra cứu ----

func (s *SQLStore) requestColumns(withSnapshot bool) string {
	cols := `ID, NAMESPACE, RECORD_KEY, ` + s.dateOut("ARCHIVE_DATE") + `, STATUS, RETRY_COUNT, ERROR_MESSAGE, ` +
		s.timeOut("NEXT_ATTEMPT_AT") + `, ` + s.timeOut("CREATED_AT") + `, ` + s.timeOut("UPDATED_AT")
	if withSnapshot {
		cols += `, SNAPSHOT`
	}
	return cols
}

type scanner interface{ Scan(dest ...any) error }

func scanRequest(sc scanner, withSnapshot bool) (Request, error) {
	var r Request
	var date string
	var errMsg, next, created, updated, snapshot sql.NullString
	dest := []any{&r.ID, &r.Namespace, &r.Key, &date, &r.Status, &r.RetryCount, &errMsg, &next, &created, &updated}
	if withSnapshot {
		dest = append(dest, &snapshot)
	}
	if err := sc.Scan(dest...); err != nil {
		return r, err
	}
	var err error
	if r.Date, err = parseDate(date); err != nil {
		return r, err
	}
	r.Error = errMsg.String
	if r.NextAttemptAt, err = parseTime(next); err != nil {
		return r, err
	}
	if r.CreatedAt, err = parseTime(created); err != nil {
		return r, err
	}
	if r.UpdatedAt, err = parseTime(updated); err != nil {
		return r, err
	}
	if hasJSON(snapshot) {
		r.Snapshot = json.RawMessage(snapshot.String)
	}
	return r, nil
}

// SubmitLookup: xem Store.
func (s *SQLStore) SubmitLookup(ctx context.Context, namespace string, date time.Time, keys []string, monthStart, now time.Time) ([]Request, error) {
	out := make([]Request, len(keys))
	err := s.tx(ctx, func(tx *sql.Tx) error {
		// Khoá namespace: các lượt tra đồng thời của cùng namespace xếp hàng, hạn mức không bị vượt.
		var limit int
		err := tx.QueryRowContext(ctx, s.q(`SELECT QUERY_LIMIT_PER_MONTH FROM COLD_NAMESPACE WHERE NAMESPACE = ?`+s.d.ForUpdate),
			namespace).Scan(&limit)
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("namespace %q: %w", namespace, ErrNotFound)
		}
		if err != nil {
			return err
		}

		existing := map[string]Request{}
		for start := 0; start < len(keys); start += inChunk {
			chunk := keys[start:min(start+inChunk, len(keys))]
			args := []any{namespace, fmtDate(date)}
			for _, k := range chunk {
				args = append(args, k)
			}
			rows, err := tx.QueryContext(ctx, s.q(`SELECT `+s.requestColumns(true)+` FROM COLD_ARCHIVE_REQUEST
				WHERE NAMESPACE = ? AND ARCHIVE_DATE = `+s.dateIn()+` AND RECORD_KEY IN (`+placeholders(len(chunk))+`)`), args...)
			if err != nil {
				return err
			}
			for rows.Next() {
				r, err := scanRequest(rows, true)
				if err != nil {
					rows.Close()
					return err
				}
				existing[r.Key] = r
			}
			rows.Close()
			if err := rows.Err(); err != nil {
				return err
			}
		}

		var fresh []int
		for i, k := range keys {
			if r, ok := existing[k]; ok {
				out[i] = r
			} else {
				fresh = append(fresh, i)
			}
		}
		if len(fresh) == 0 {
			return nil
		}
		var used int
		if err := tx.QueryRowContext(ctx, s.q(`SELECT COUNT(*) FROM COLD_ARCHIVE_REQUEST
			WHERE NAMESPACE = ? AND CREATED_AT >= `+s.timeIn()), namespace, s.fmtTime(monthStart)).Scan(&used); err != nil {
			return err
		}
		if used+len(fresh) > limit {
			return fmt.Errorf("%w: used %d, requested %d new, limit %d", ErrQuotaExceeded, used, len(fresh), limit)
		}
		insert := s.q(`INSERT INTO COLD_ARCHIVE_REQUEST (ID, NAMESPACE, RECORD_KEY, ARCHIVE_DATE, STATUS, RETRY_COUNT,
			CREATED_AT, UPDATED_AT) VALUES (?, ?, ?, ` + s.dateIn() + `, ?, 0, ` + s.timeIn() + `, ` + s.timeIn() + `)`)
		ts := s.fmtTime(now)
		for _, i := range fresh {
			r := Request{ID: newID(), Namespace: namespace, Key: keys[i], Date: date, Status: StatusPending,
				CreatedAt: now.UTC(), UpdatedAt: now.UTC(), New: true}
			if _, err := tx.ExecContext(ctx, insert, r.ID, namespace, r.Key, fmtDate(date), StatusPending, ts, ts); err != nil {
				return err
			}
			out[i] = r
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// GetRequest trả yêu cầu, ErrNotFound nếu không có.
func (s *SQLStore) GetRequest(ctx context.Context, id string) (Request, error) {
	r, err := scanRequest(s.db.QueryRowContext(ctx, s.q(`SELECT `+s.requestColumns(true)+
		` FROM COLD_ARCHIVE_REQUEST WHERE ID = ?`), id), true)
	if errors.Is(err, sql.ErrNoRows) {
		return r, fmt.Errorf("request %q: %w", id, ErrNotFound)
	}
	return r, err
}

// DuePending trả yêu cầu PENDING đến hạn.
func (s *SQLStore) DuePending(ctx context.Context, now time.Time, limit int) ([]Request, error) {
	rows, err := s.db.QueryContext(ctx, s.q(`SELECT `+s.requestColumns(false)+` FROM COLD_ARCHIVE_REQUEST
		WHERE STATUS = ? AND (NEXT_ATTEMPT_AT IS NULL OR NEXT_ATTEMPT_AT <= `+s.timeIn()+`)
		ORDER BY NAMESPACE, ARCHIVE_DATE, RECORD_KEY`+s.d.Limit(limit)), StatusPending, s.fmtTime(now))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Request
	for rows.Next() {
		r, err := scanRequest(rows, false)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// CompleteRequest: xem Store.
func (s *SQLStore) CompleteRequest(ctx context.Context, id, status string, snapshot json.RawMessage, errMsg string, now time.Time) error {
	if status != StatusValidated && status != StatusFailed {
		return fmt.Errorf("invalid final status: %q", status)
	}
	ts := s.fmtTime(now)
	return s.tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, s.q(`UPDATE COLD_ARCHIVE_REQUEST SET STATUS = ?, SNAPSHOT = ?, ERROR_MESSAGE = ?,
			NEXT_ATTEMPT_AT = NULL, UPDATED_AT = `+s.timeIn()+` WHERE ID = ? AND STATUS = ?`),
			status, s.snapshotArg(snapshot), nullString(truncate(errMsg)), ts, id, StatusPending)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return nil
		}
		_, err = tx.ExecContext(ctx, s.q(`INSERT INTO COLD_WEBHOOK_DELIVERY
			(REQUEST_ID, WEBHOOK_ID, STATUS, ATTEMPTS, NEXT_ATTEMPT_AT, CREATED_AT, UPDATED_AT)
			SELECT ?, w.ID, ?, 0, `+s.timeIn()+`, `+s.timeIn()+`, `+s.timeIn()+`
			FROM COLD_WEBHOOK w JOIN COLD_ARCHIVE_REQUEST r ON r.NAMESPACE = w.NAMESPACE
			WHERE r.ID = ? AND w.ACTIVE = 'Y'`), id, DeliveryPending, ts, ts, ts, id)
		return err
	})
}

// DeferRequest: xem Store.
func (s *SQLStore) DeferRequest(ctx context.Context, id string, addRetry int, errMsg string, next, now time.Time) error {
	_, err := s.db.ExecContext(ctx, s.q(`UPDATE COLD_ARCHIVE_REQUEST SET RETRY_COUNT = RETRY_COUNT + ?, ERROR_MESSAGE = ?,
		NEXT_ATTEMPT_AT = `+s.timeIn()+`, UPDATED_AT = `+s.timeIn()+` WHERE ID = ? AND STATUS = ?`),
		addRetry, nullString(truncate(errMsg)), s.fmtTime(next), s.fmtTime(now), id, StatusPending)
	return err
}

// ---- webhook ----

// UpsertWebhook: xem Store.
func (s *SQLStore) UpsertWebhook(ctx context.Context, namespace, url string, active bool, now time.Time) (Webhook, error) {
	w := Webhook{Namespace: namespace, URL: url, Active: active}
	flag := "N"
	if active {
		flag = "Y"
	}
	err := s.tx(ctx, func(tx *sql.Tx) error {
		var exists int
		err := tx.QueryRowContext(ctx, s.q(`SELECT 1 FROM COLD_NAMESPACE WHERE NAMESPACE = ?`), namespace).Scan(&exists)
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("namespace %q: %w", namespace, ErrNotFound)
		}
		if err != nil {
			return err
		}
		var created sql.NullString
		err = tx.QueryRowContext(ctx, s.q(`SELECT ID, `+s.timeOut("CREATED_AT")+` FROM COLD_WEBHOOK
			WHERE NAMESPACE = ? AND URL = ?`), namespace, url).Scan(&w.ID, &created)
		ts := s.fmtTime(now)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			w.ID, w.CreatedAt = newID(), now.UTC()
			_, err = tx.ExecContext(ctx, s.q(`INSERT INTO COLD_WEBHOOK (ID, NAMESPACE, URL, ACTIVE, CREATED_AT, UPDATED_AT)
				VALUES (?, ?, ?, ?, `+s.timeIn()+`, `+s.timeIn()+`)`), w.ID, namespace, url, flag, ts, ts)
		case err == nil:
			if w.CreatedAt, err = parseTime(created); err != nil {
				return err
			}
			_, err = tx.ExecContext(ctx, s.q(`UPDATE COLD_WEBHOOK SET ACTIVE = ?, UPDATED_AT = `+s.timeIn()+` WHERE ID = ?`),
				flag, ts, w.ID)
		}
		w.UpdatedAt = now.UTC()
		return err
	})
	return w, err
}

// DueDeliveries: xem Store.
func (s *SQLStore) DueDeliveries(ctx context.Context, now time.Time, limit int) ([]Delivery, error) {
	cols := `d.REQUEST_ID, d.WEBHOOK_ID, w.URL, d.ATTEMPTS, r.NAMESPACE, r.RECORD_KEY, ` + s.dateOut("r.ARCHIVE_DATE") +
		`, r.STATUS, r.ERROR_MESSAGE, r.SNAPSHOT`
	rows, err := s.db.QueryContext(ctx, s.q(`SELECT `+cols+` FROM COLD_WEBHOOK_DELIVERY d
		JOIN COLD_WEBHOOK w ON w.ID = d.WEBHOOK_ID
		JOIN COLD_ARCHIVE_REQUEST r ON r.ID = d.REQUEST_ID
		WHERE d.STATUS = ? AND w.ACTIVE = 'Y' AND d.NEXT_ATTEMPT_AT <= `+s.timeIn()+`
		ORDER BY d.NEXT_ATTEMPT_AT`+s.d.Limit(limit)), DeliveryPending, s.fmtTime(now))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Delivery
	for rows.Next() {
		var d Delivery
		var date string
		var errMsg, snapshot sql.NullString
		if err := rows.Scan(&d.RequestID, &d.WebhookID, &d.URL, &d.Attempts, &d.Request.Namespace, &d.Request.Key,
			&date, &d.Request.Status, &errMsg, &snapshot); err != nil {
			return nil, err
		}
		d.Request.ID = d.RequestID
		if d.Request.Date, err = parseDate(date); err != nil {
			return nil, err
		}
		d.Request.Error = errMsg.String
		if hasJSON(snapshot) {
			d.Request.Snapshot = json.RawMessage(snapshot.String)
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// UpdateDelivery: xem Store.
func (s *SQLStore) UpdateDelivery(ctx context.Context, requestID, webhookID, status string, attempts int, next time.Time, lastErr string, now time.Time) error {
	_, err := s.db.ExecContext(ctx, s.q(`UPDATE COLD_WEBHOOK_DELIVERY SET STATUS = ?, ATTEMPTS = ?,
		NEXT_ATTEMPT_AT = `+s.timeIn()+`, LAST_ERROR = ?, UPDATED_AT = `+s.timeIn()+`
		WHERE REQUEST_ID = ? AND WEBHOOK_ID = ?`),
		status, attempts, s.fmtTime(next), nullString(truncate(lastErr)), s.fmtTime(now), requestID, webhookID)
	return err
}

// ---- tiện ích ----

func (s *SQLStore) tx(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		tx.Rollback()
		return err
	}
	return tx.Commit()
}

func placeholders(n int) string {
	return strings.TrimSuffix(strings.Repeat("?, ", n), ", ")
}

// RebindNumbered đổi mọi '?' thành :1, :2... (Oracle). SQL của SQLStore không có '?' trong chuỗi hằng.
func RebindNumbered(query string) string {
	var b strings.Builder
	n := 0
	for _, r := range query {
		if r == '?' {
			n++
			fmt.Fprintf(&b, ":%d", n)
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}
