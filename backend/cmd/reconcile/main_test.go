package main

import (
	"testing"
	"time"
)

func TestParseClock(t *testing.T) {
	c, err := parseClock("03:00")
	if err != nil || c.hour != 3 || c.minute != 0 {
		t.Fatalf("parseClock(03:00) = %+v, %v", c, err)
	}
	if c.String() != "03:00" {
		t.Fatalf("String() = %q", c.String())
	}
	if _, err := parseClock("24:00"); err == nil {
		t.Fatal("期望 24:00 报错")
	}
	if _, err := parseClock("abc"); err == nil {
		t.Fatal("期望非法格式报错")
	}
}

func TestClockAtUsesWallClock(t *testing.T) {
	loc := time.FixedZone("CST", 8*3600)
	now := time.Date(2026, 12, 10, 15, 30, 0, 0, loc)
	at := clock{3, 0}.at(now)
	want := time.Date(2026, 12, 10, 3, 0, 0, 0, loc)
	if !at.Equal(want) {
		t.Fatalf("at() = %v, want %v", at, want)
	}
}
