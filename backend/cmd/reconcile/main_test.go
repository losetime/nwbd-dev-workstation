package main

import (
	"testing"
	"time"
)

func TestParseClock(t *testing.T) {
	c, err := parseClock("02:10")
	if err != nil || c.hour != 2 || c.minute != 10 {
		t.Fatalf("parseClock(02:10) = %+v, %v", c, err)
	}
	if c.String() != "02:10" {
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
	at := clock{2, 10}.at(now)
	want := time.Date(2026, 12, 10, 2, 10, 0, 0, loc)
	if !at.Equal(want) {
		t.Fatalf("at() = %v, want %v", at, want)
	}
}
