package main

import (
	"fmt"
	"math/rand/v2"
	"strconv"
	"time"
)

// gen giữ trạng thái của dòng đang sinh; các cột liên quan (số tiền, trạng thái, thời điểm) dùng chung.
type gen struct {
	rng *rand.Rand

	seq      int64
	created  time.Time
	ok       bool   // giao dịch thành công (~94%)
	amount   int64  // VND
	key      string // TRANSACTION_REFERENCE_NUMBER (rỗng = NULL)
	prevKey  string
	bankFrom string
	bankTo   string
	customer string
}

var (
	banks     = []string{"970422", "970436", "970415", "970418", "970407", "970405", "970432", "970423"}
	channels  = []string{"MOBILE", "MOBILE", "MOBILE", "MOBILE", "INTERNET", "INTERNET", "ATM"}
	names     = []string{"NGUYEN VAN AN", "TRAN THI BINH", "LE VAN CUONG", "PHAM THI DUNG", "HOANG VAN EM", "VU THI HOA", "DANG VAN KHOA", "BUI THI LAN"}
	contents  = []string{"chuyen tien", "thanh toan hoa don dien", "tra tien hang", "gui tien hoc phi", "chuyen khoan noi bo", "thanh toan don hang"}
	failCodes = []string{"05", "51", "68", "91"}
	failDescs = map[string]string{
		"05": "Do not honor", "51": "Insufficient funds", "68": "Response received too late", "91": "Issuer or switch inoperative",
	}
	branches = []string{"VN0010001", "VN0010002", "VN0010015", "VN0010123"}
)

func (g *gen) pick(s []string) string { return s[g.rng.IntN(len(s))] }
func (g *gen) chance(p float64) bool  { return g.rng.Float64() < p }
func (g *gen) digits(n int) string {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte('0' + g.rng.IntN(10))
	}
	return string(b)
}
func (g *gen) hex(n int) string {
	const h = "0123456789abcdef"
	b := make([]byte, n)
	for i := range b {
		b[i] = h[g.rng.IntN(16)]
	}
	return string(b)
}

// next chuẩn bị các giá trị dùng chung của dòng i.
func (g *gen) next(i int64, created time.Time) {
	g.seq, g.created = i, created
	g.ok = !g.chance(0.06)
	// Số tiền: phần lớn tròn nghìn, phân bố lệch về số nhỏ.
	g.amount = int64(1+g.rng.IntN(500)) * 1000
	if g.chance(0.1) {
		g.amount *= 100
	}
	g.bankFrom, g.bankTo, g.customer = "970422", g.pick(banks), g.pick(names)
	switch {
	case g.chance(0.0005):
		g.key = ""
	case g.prevKey != "" && g.chance(0.001):
		g.key = g.prevKey // trùng key với dòng trước (giao dịch gửi lại)
	default:
		g.key = "FT" + created.Format("060102") + fmt.Sprintf("%010d", i) + g.digits(2)
		g.prevKey = g.key
	}
}

func nullIf(cond bool, v string) string {
	if cond {
		return null
	}
	return v
}

func date(t time.Time) string      { return t.Format("2006-01-02 15:04:05") }
func timestamp(t time.Time) string { return t.Format("2006-01-02 15:04:05.000000") }

type column struct {
	name  string
	value func(g *gen) string
}

// columns đúng thứ tự DDL trong docs/SYSTEM_DESIGN.md (test kiểm).
var columns = []column{
	{"ID", func(g *gen) string { return g.hex(32) }},
	{"TRANSACTION_ID", func(g *gen) string { return "TXN" + g.created.Format("20060102") + fmt.Sprintf("%012d", g.seq) }},
	{"PRIMARY_ACCOUNT_NUMBER", func(g *gen) string { return "9704" + g.digits(12) }},
	{"PROCESSING_CODE", func(g *gen) string { return g.pick([]string{"912020", "912020", "912020", "432020"}) }},
	{"TRANSACTION_AMOUNT", func(g *gen) string { return strconv.FormatInt(g.amount*100, 10) }},
	{"SETTLEMENT_AMOUNT", func(g *gen) string { return strconv.FormatInt(g.amount, 10) + ".000" }},
	{"CARDHOLDER_BILLING_AMOUNT", func(g *gen) string { return strconv.FormatInt(g.amount*100, 10) }},
	{"TRANSMISSION_DATE_AND_TIME", func(g *gen) string { return g.created.Format("0102150405") }},
	{"SETTLEMENT_CONVERSION_RATE", func(g *gen) string { return nullIf(g.chance(0.8), "61000000") }},
	{"CARDHOLDER_BILLING_CONVERSION_RATE", func(g *gen) string { return nullIf(g.chance(0.9), "61000000") }},
	{"SYSTEM_TRACE_AUDIT_NUMBER", func(g *gen) string { return fmt.Sprintf("%06d", g.seq%1_000_000) }},
	{"TIME_LOCAL_TRANSACTION", func(g *gen) string { return g.created.Format("150405") }},
	{"DATE_LOCAL_TRANSACTION", func(g *gen) string { return g.created.Format("0102") }},
	{"DATE_SETTLEMENT", func(g *gen) string { return g.created.Format("0102") }},
	{"MERCHANT_CATEGORY_CODE", func(g *gen) string { return g.pick([]string{"6011", "6011", "4829", "6012"}) }},
	{"ACCEPTING_INSTITUTION_COUNTRY_CODE", func(g *gen) string { return "704" }},
	{"POINT_OF_SERVICE_ENTRY_MODE_CODE", func(g *gen) string { return g.pick([]string{"000", "000", "012"}) }},
	{"POINT_OF_SERVICE_CONDITION_CODE", func(g *gen) string { return "00" }},
	{"ACCEPTING_INSTITUTION_IDENTIFICATION_CODE", func(g *gen) string { return g.bankFrom }},
	{"FORWARD_ID", func(g *gen) string { return g.bankFrom }},
	{"RETRIEVAL_REFERENCE_NUMBER", func(g *gen) string { return g.digits(12) }},
	{"AUTHORIZATION_IDENTIFICATION_RESPONSE", func(g *gen) string { return nullIf(!g.ok, g.digits(6)) }},
	{"RESPONSE_CODE", func(g *gen) string {
		if g.ok {
			return "00"
		}
		return g.pick(failCodes)
	}},
	{"CARD_ACCEPTOR_TERMINAL_IDENTIFICATION", func(g *gen) string { return g.pick([]string{"MBAPP001", "MBAPP001", "IBANK001", "ATM00123"}) }},
	{"CARD_ACCEPTOR_IDENTIFICATION_CODE", func(g *gen) string { return "MB0000000000001" }},
	{"CARD_ACCEPTOR_NAME_AND_LOCATION", func(g *gen) string { return "MB BANK HA NOI VNM" }},
	{"ADDITIONAL_DATA_PRIVATE", func(g *gen) string {
		if g.chance(0.7) {
			return null
		}
		return fmt.Sprintf("0115%s0210%s0306IBFT20408%s05%03d%s", g.bankTo, g.digits(10), g.created.Format("20060102"),
			len(g.customer), g.customer)
	}},
	{"CUSTOMER_INFO", func(g *gen) string { return g.customer }},
	{"CUSTOMER_ADD_INFO", func(g *gen) string { return nullIf(g.chance(0.9), "KH uu tien") }},
	{"TRANSACTION_CURRENCY_CODE", func(g *gen) string { return "704" }},
	{"SETTLEMENT_CURRENCY_CODE", func(g *gen) string { return "704" }},
	{"CURRENCY_CODE_CARDHOLDER_BILLING", func(g *gen) string { return nullIf(g.chance(0.3), "704") }},
	{"USER_DEFINED_FIELD", func(g *gen) string { return nullIf(g.chance(0.95), "UDF") }},
	{"SERVICE_CODE", func(g *gen) string { return g.pick([]string{"IBFT", "IBFT", "IBFT", "QRIBFT"}) }},
	{"TRANSACTION_REFERENCE_NUMBER", func(g *gen) string { return nullIf(g.key == "", g.key) }},
	{"SETTLEMENT_CODE", func(g *gen) string { return "1" }},
	{"PAYMENT_CODE", func(g *gen) string { return nullIf(g.chance(0.9), "PAY"+g.digits(5)) }},
	{"RECEIVING_INSTITUTION_IDENTIFICATION_CODE", func(g *gen) string { return g.bankTo }},
	{"FROM_ACCOUNT_IDENTIFICATION", func(g *gen) string { return g.digits(13) }},
	{"TO_ACCOUNT_IDENTIFICATION", func(g *gen) string { return g.digits(10 + g.rng.IntN(5)) }},
	{"CONTENT_TRANSFERS", func(g *gen) string { return g.customer + " " + g.pick(contents) + " " + g.digits(6) }},
	{"INFOR_CARDHOLDER_OR_ACCT_HOLDER_BENECIARY", func(g *gen) string { return g.pick(names) }},
	{"MESSAGE_AUTH_CODE", func(g *gen) string { return nullIf(g.chance(0.5), g.hex(16)) }},
	{"T24_STATUS", func(g *gen) string { return statusOf(g) }},
	{"FT", func(g *gen) string {
		return nullIf(!g.ok, "FT"+g.created.Format("06")+g.created.Format("002")+g.digits(5))
	}},
	{"W4_STATUS", func(g *gen) string { return nullIf(g.chance(0.95), "SUCCESS") }},
	{"W4_REFERENCE_NUMBER", func(g *gen) string { return nullIf(g.chance(0.95), g.digits(12)) }},
	{"PARTNER_STATUS", func(g *gen) string { return statusOf(g) }},
	{"TRANSACTION_STATUS", func(g *gen) string { return statusOf(g) }},
	{"MAX_RETRY", func(g *gen) string { return "3" }},
	{"NAPAS_STATUS", func(g *gen) string { return nullIf(!g.ok, "APPROVED") }},
	{"REVERT_STATUS", func(g *gen) string { return nullIf(g.ok, "REVERTED") }},
	{"RECONCILE_MB", func(g *gen) string { return g.pick([]string{"Y", "Y", "Y", "N"}) }},
	{"RETRY_STATUS", func(g *gen) string { return nullIf(g.ok, "RETRIED") }},
	{"RETRY_TIME", func(g *gen) string { return nullIf(g.ok, timestamp(g.created.Add(30*time.Second))) }},
	{"RETRY_NUMBER", func(g *gen) string {
		if g.ok {
			return "0"
		}
		return strconv.Itoa(1 + g.rng.IntN(3))
	}},
	{"CREATE_TIME", func(g *gen) string { return date(g.created) }},
	{"ERROR_CODE", func(g *gen) string { return nullIf(g.ok, "E"+g.pick(failCodes)) }},
	{"ERROR_DESC", func(g *gen) string {
		if g.ok {
			return null
		}
		return failDescs[g.pick(failCodes)] + ", ma loi tu he thong doi tac, vui long thu lai sau"
	}},
	{"WAY4_WALLET_REFERENCE_NUMBER", func(g *gen) string { return nullIf(g.chance(0.97), g.digits(16)) }},
	{"WALLET_STATUS", func(g *gen) string { return nullIf(g.chance(0.97), "ACTIVE") }},
	{"NUMBER_TRANSACTION_QUERY", func(g *gen) string { return strconv.Itoa(g.rng.IntN(2)) }},
	{"ACTION_REVERT", func(g *gen) string { return nullIf(g.ok, "AUTO") }},
	{"CHANNEL", func(g *gen) string { return g.pick(channels) }},
	{"SOURCE_CHANNEL", func(g *gen) string { return g.pick([]string{"MB", "MB", "MB", "BIZ"}) }},
	{"MSG_ID", func(g *gen) string { return g.hex(32) }},
	{"DIRECTION", func(g *gen) string { return g.pick([]string{"OUT", "OUT", "OUT", "IN"}) }},
	{"SOURCE_TYPE", func(g *gen) string { return g.pick([]string{"ACCOUNT", "ACCOUNT", "CARD"}) }},
	{"AMOUNT_BEFORE_CHARGE", func(g *gen) string { return strconv.FormatInt(g.amount, 10) }},
	{"CREATED_AT", func(g *gen) string { return date(g.created) }},
	{"MID_ACCOUNT", func(g *gen) string { return nullIf(g.chance(0.9), g.digits(12)) }},
	{"RECONCILE_DATE", func(g *gen) string {
		return nullIf(g.chance(0.2), date(time.Date(g.created.Year(), g.created.Month(), g.created.Day()+1, 0, 0, 0, 0, time.UTC)))
	}},
	{"TRANSACTION_TYPE", func(g *gen) string { return "REAL_TIME" }},
	{"ASYNC_STATUS", func(g *gen) string { return nullIf(g.chance(0.9), "DONE") }},
	{"BRANCH_CODE", func(g *gen) string { return g.pick(branches) }},
	{"CREDIT_HIDDEN_ACCOUNT", func(g *gen) string { return nullIf(g.chance(0.95), g.digits(12)) }},
	{"TXN_REFERENCE", func(g *gen) string { return nullIf(g.chance(0.5), "REF"+g.digits(12)) }},
	{"ORIG_TRANSACTION_REFERENCE_NUMBER", func(g *gen) string { return nullIf(g.ok, g.prevKey) }},
	{"HMAC_VALIDATE_RESULT", func(g *gen) string { return "VALID" }},
	{"SCANNED_DATE", func(g *gen) string { return nullIf(g.chance(0.8), date(g.created.Add(time.Hour))) }},
	{"T24_APPROVED_TIME", func(g *gen) string { return nullIf(!g.ok, date(g.created.Add(2*time.Second))) }},
	{"MARKUP_EXCHANGE_RATE", func(g *gen) string { return nullIf(g.chance(0.98), "1.0") }},
	{"FEE_AMOUNT", func(g *gen) string { return g.pick([]string{"0", "0", "0", "1100", "3300"}) }},
	{"MARKUP_PROFIT_AMOUNT", func(g *gen) string { return nullIf(g.chance(0.98), "0") }},
	{"CHANNEL_SETTLEMENT_AMOUNT", func(g *gen) string { return nullIf(g.chance(0.25), strconv.FormatInt(g.amount, 10)+".000") }},
	{"META_DATA", func(g *gen) string {
		if g.chance(0.7) {
			return null
		}
		return fmt.Sprintf(`{"device":"%s","appVersion":"6.%d.%d","ip":"10.%d.%d.%d","sessionId":"%s","channel":"%s"}`,
			g.pick([]string{"ios", "android"}), g.rng.IntN(5), g.rng.IntN(20), g.rng.IntN(256), g.rng.IntN(256), g.rng.IntN(256),
			g.hex(24), g.pick(channels))
	}},
}

func statusOf(g *gen) string {
	if g.ok {
		return "SUCCESS"
	}
	return g.pick([]string{"FAILED", "FAILED", "TIMEOUT"})
}
