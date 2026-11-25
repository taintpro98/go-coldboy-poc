package main

import (
	"testing"

	"go.uber.org/fx"
)

// Đồ thị phụ thuộc fx đầy đủ, không thiếu provider (không chạy constructor nào).
func TestOptionsValid(t *testing.T) {
	if err := fx.ValidateApp(options()...); err != nil {
		t.Fatal(err)
	}
}
