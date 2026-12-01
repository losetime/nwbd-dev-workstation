package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestDownloadContractDraftPDF(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/pdf")
		w.Header().Set("Content-Disposition", `attachment; filename="contract.pdf"`)
		_, _ = w.Write([]byte("%PDF-1.7 test"))
	}))
	defer server.Close()

	draft, err := downloadContractDraft(context.Background(), server.URL+"/download", contractDraftMaxBytes)
	if err != nil {
		t.Fatalf("下载失败：%v", err)
	}
	if draft.Name != "contract.pdf" {
		t.Fatalf("文件名=%q", draft.Name)
	}
	if draft.ContentType != "application/pdf" {
		t.Fatalf("类型=%q", draft.ContentType)
	}
	if string(draft.Content) != "%PDF-1.7 test" {
		t.Fatalf("内容=%q", string(draft.Content))
	}
}

func TestDownloadContractDraftHTML(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte("<!doctype html><html><body>login</body></html>"))
	}))
	defer server.Close()

	if _, err := downloadContractDraft(context.Background(), server.URL, contractDraftMaxBytes); err == nil {
		t.Fatal("网页应该被当成下载失败")
	}
}

func TestDownloadContractDraftHTTPError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "not found", http.StatusNotFound)
	}))
	defer server.Close()

	if _, err := downloadContractDraft(context.Background(), server.URL+"/missing.pdf", contractDraftMaxBytes); err == nil {
		t.Fatal("404 应该失败")
	}
}

func TestDownloadContractDraftBadScheme(t *testing.T) {
	if _, err := downloadContractDraft(context.Background(), "file:///etc/passwd", contractDraftMaxBytes); err == nil {
		t.Fatal("非 http/https 应该失败")
	}
}
