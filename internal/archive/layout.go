package archive

import (
	"fmt"
	"path/filepath"
	"regexp"
	"time"
)

// safeName: namespace và prefix nằm trong đường dẫn, chỉ cho phép ký tự an toàn (không '/', không '..').
var safeName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// DayPath trả thư mục archive của một ngày: <root>/<namespace>/YYYY/MM/<prefix>-YYYYMMDD.
// Chỉ phần ngày của day được dùng (theo múi giờ của day).
func DayPath(root, namespace, prefix string, day time.Time) (string, error) {
	if !safeName.MatchString(namespace) || namespace == "." || namespace == ".." {
		return "", fmt.Errorf("archive: namespace không hợp lệ: %q", namespace)
	}
	if !safeName.MatchString(prefix) {
		return "", fmt.Errorf("archive: prefix không hợp lệ: %q", prefix)
	}
	return filepath.Join(root, namespace, day.Format("2006"), day.Format("01"),
		prefix+"-"+day.Format("20060102")), nil
}
