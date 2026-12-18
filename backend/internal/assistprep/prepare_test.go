package assistprep

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDownloadAssistHTTPFileXLSX(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
		w.Header().Set("Content-Disposition", `attachment; filename="procurement.xlsx"`)
		_, _ = w.Write([]byte("PK\x03\x04xlsx-body"))
	}))
	defer server.Close()

	file, err := downloadAssistHTTPFile(context.Background(), server.URL+"/download", assistResultMaxBytes)
	if err != nil {
		t.Fatalf("下载失败：%v", err)
	}
	if file.Name != "procurement.xlsx" {
		t.Fatalf("文件名 = %q", file.Name)
	}
	if !looksLikeZip(file.Content) {
		t.Fatal("应识别为 zip/xlsx 内容")
	}
}

func TestDownloadAssistHTTPFileUTF8Name(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Disposition", `attachment; filename*=UTF-8''%E9%87%87%E8%B4%AD%E7%BB%93%E6%9E%9C.xlsx`)
		_, _ = w.Write([]byte("PK\x03\x04data"))
	}))
	defer server.Close()

	file, err := downloadAssistHTTPFile(context.Background(), server.URL, assistResultMaxBytes)
	if err != nil {
		t.Fatalf("下载失败：%v", err)
	}
	if file.Name != "采购结果.xlsx" {
		t.Fatalf("文件名 = %q", file.Name)
	}
}

func TestDownloadAssistHTTPFileRejectsHTML(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte("<!doctype html><html><body>login</body></html>"))
	}))
	defer server.Close()

	if _, err := downloadAssistHTTPFile(context.Background(), server.URL, assistResultMaxBytes); err == nil {
		t.Fatal("网页应判定为下载失败")
	}
}

func TestDownloadAssistHTTPFileRejectsOversize(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(strings.Repeat("x", 64)))
	}))
	defer server.Close()

	if _, err := downloadAssistHTTPFile(context.Background(), server.URL, 32); err == nil {
		t.Fatal("超过大小上限应失败")
	}
}

func TestDownloadAssistHTTPFileRequiresHTTP(t *testing.T) {
	if _, err := downloadAssistHTTPFile(context.Background(), "file:///etc/passwd", assistResultMaxBytes); err == nil {
		t.Fatal("非 http/https 地址应失败")
	}
}

func TestContractNameScorePrefersTechnicalRequirement(t *testing.T) {
	if contractNameScore("合同技术要求.docx") <= contractNameScore("合同扫描件.pdf") {
		t.Fatal("技术要求的优先级应高于普通合同扫描件")
	}
	if !isContractExt("技术协议.PDF") || isContractExt("技术协议.xlsx") {
		t.Fatal("合同扩展名判断错误")
	}
}
