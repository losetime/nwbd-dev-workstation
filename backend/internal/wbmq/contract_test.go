package wbmq

import (
	"bytes"
	"encoding/json"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"
)

var fixedNow = time.Date(2026, 12, 18, 15, 4, 5, 0, time.FixedZone("CST", 8*3600))

func decodeTopLevelMap(t *testing.T, raw []byte) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("JSON 解析失败：%v\n%s", err, raw)
	}
	return out
}

func topLevelKeys(t *testing.T, raw []byte) []string {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(raw))
	tok, err := dec.Token()
	if err != nil || tok != json.Delim('{') {
		t.Fatalf("不是 JSON 对象：%v %s", err, raw)
	}
	var keys []string
	for dec.More() {
		keyTok, err := dec.Token()
		if err != nil {
			t.Fatalf("读取 key 失败：%v", err)
		}
		keys = append(keys, keyTok.(string))
		var skip json.RawMessage
		if err := dec.Decode(&skip); err != nil {
			t.Fatalf("跳过 value 失败：%v", err)
		}
	}
	return keys
}

func dataKeys(t *testing.T, raw []byte) []string {
	t.Helper()
	var body struct {
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatalf("解析 data 失败：%v", err)
	}
	return topLevelKeys(t, body.Data)
}

func assertFixedEnvelope(t *testing.T, raw []byte) map[string]any {
	t.Helper()
	wantTop := []string{
		"messageId", "eventKey", "eventType", "senderWorkbench", "senderName",
		"senderStaffId", "title", "content", "link", "createdAt", "recipients", "data",
	}
	if got := topLevelKeys(t, raw); strings.Join(got, ",") != strings.Join(wantTop, ",") {
		t.Fatalf("顶层字段或顺序错误：\n got=%v\nwant=%v", got, wantTop)
	}
	wantData := []string{
		"projectCode", "projectName", "occurredAt", "fileUrl", "dirName",
		"source", "note", "decision", "archivedAt",
	}
	if got := dataKeys(t, raw); strings.Join(got, ",") != strings.Join(wantData, ",") {
		t.Fatalf("data 字段或顺序错误：\n got=%v\nwant=%v", got, wantData)
	}
	m := decodeTopLevelMap(t, raw)
	for _, key := range wantTop {
		v, ok := m[key]
		if !ok {
			t.Fatalf("缺少字段 %s", key)
		}
		if v == nil {
			t.Fatalf("字段 %s 不应为 null", key)
		}
	}
	for _, key := range []string{"messageId", "eventKey", "eventType", "senderWorkbench", "senderName",
		"senderStaffId", "title", "content", "link", "createdAt"} {
		if _, ok := m[key].(string); !ok {
			t.Fatalf("字段 %s 应为字符串：%T %v", key, m[key], m[key])
		}
	}
	recipients, ok := m["recipients"].([]any)
	if !ok || len(recipients) != 0 {
		t.Fatalf("recipients 应为空数组：%#v", m["recipients"])
	}
	data, ok := m["data"].(map[string]any)
	if !ok {
		t.Fatalf("data 应为对象：%T", m["data"])
	}
	for _, key := range wantData {
		if _, ok := data[key].(string); !ok {
			t.Fatalf("data.%s 应为字符串：%T", key, data[key])
		}
	}
	return m
}

func TestEnvelopeJSONFixedFormatForAllEvents(t *testing.T) {
	events := []Envelope{
		BuildProjectArchived(ArchiveInput{
			ProjectID: "1024", ProjectCode: "26HT112", ProjectName: "课程考核管理系统",
			DirName: "26HT112", Source: "rd-workbench", SenderStaffID: "",
			NextcloudBase: "https://files.workbench.nwbd.net", NextcloudRoot: "项目", Now: fixedNow,
		}),
		BuildProjectClosed(ProjectClosedInput{
			ProjectID: "1024", ProjectCode: "26HT112", ProjectName: "课程考核管理系统", Now: fixedNow,
		}),
		BuildPriceCompareResult(PriceCompareResultInput{
			EventKey: "cmp-XJ-2026-0001-r1", ProjectCode: "26HT112", ProjectName: "课程考核管理系统",
			Decision: DecisionAgree, Now: fixedNow,
		}),
		NewEnvelope(EventProcurementPriceCompareCompleted, "cmp-2026-0001", SenderProcurementWorkbench,
			SenderProcurementName, "", "比价完成，请确认", "供应商 A/B 比价完成", "",
			Data{ProjectCode: "26HT112", ProjectName: "课程考核管理系统", OccurredAt: FormatISO(fixedNow),
				FileURL: "https://files.example.com/result.xlsx", Source: "procurement-workbench"}, fixedNow),
		NewEnvelope(EventQualityReviewRejected, "qa-review-2026-0009", SenderQualityWorkbench,
			SenderQualityName, "", "质量审查不通过", "缺少签字页", "",
			Data{ProjectCode: "26HT112", ProjectName: "课程考核管理系统", OccurredAt: FormatISO(fixedNow),
				Source: "quality-workbench"}, fixedNow),
	}
	for _, env := range events {
		raw, err := env.Marshal()
		if err != nil {
			t.Fatalf("%s 序列化失败：%v", env.EventType, err)
		}
		m := assertFixedEnvelope(t, raw)
		if m["eventType"] != env.EventType {
			t.Fatalf("eventType 不符：%v", m["eventType"])
		}
		if m["messageId"] != env.MessageID {
			t.Fatalf("messageId 不符")
		}
	}
}

func TestNewEnvelopeUUIDAndNilRecipients(t *testing.T) {
	a := NewEnvelope(EventQualityReviewRejected, "k", SenderRDWorkbench, SenderRDName, "", "t", "c", "", Data{}, fixedNow)
	b := NewEnvelope(EventQualityReviewRejected, "k", SenderRDWorkbench, SenderRDName, "", "t", "c", "", Data{}, fixedNow)
	uuidV4 := regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
	if !uuidV4.MatchString(a.MessageID) {
		t.Fatalf("messageId 不是 UUID v4：%q", a.MessageID)
	}
	if a.MessageID == b.MessageID {
		t.Fatal("每条消息的 messageId 必须唯一")
	}
	a.Recipients = nil
	raw, err := a.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw, []byte("null")) {
		t.Fatalf("序列化不应出现 null：%s", raw)
	}
	if !bytes.Contains(raw, []byte(`"recipients":[]`)) {
		t.Fatalf("nil recipients 应输出 []：%s", raw)
	}
}

func TestArchiveEnvelopeMatchesContract(t *testing.T) {
	env := BuildProjectArchived(ArchiveInput{
		ProjectID: "1024", ProjectCode: "26HT112", ProjectName: "课程考核管理系统",
		DirName: "26HT112", Source: "rd-workbench",
		NextcloudBase: "https://files.workbench.nwbd.net", NextcloudRoot: "项目", Now: fixedNow,
	})
	if env.EventType != EventRDProjectArchived {
		t.Fatalf("eventType=%q", env.EventType)
	}
	if env.EventKey != "archive:1024:20261218150405" {
		t.Fatalf("eventKey=%q", env.EventKey)
	}
	if env.SenderWorkbench != "rd" || env.SenderName != "研发工作台" || env.SenderStaffID != "" {
		t.Fatalf("sender=%+v", env)
	}
	if env.Title != "项目归档通知" {
		t.Fatalf("title=%q", env.Title)
	}
	if env.Content != "项目【26HT112 课程考核管理系统】已结束，请查收归档资料。" {
		t.Fatalf("content=%q", env.Content)
	}
	if env.CreatedAt != "2026-12-18T15:04:05+08:00" {
		t.Fatalf("createdAt=%q", env.CreatedAt)
	}
	if env.Data.ProjectCode != "26HT112" || env.Data.ProjectName != "课程考核管理系统" ||
		env.Data.OccurredAt != "2026-12-18T15:04:05+08:00" ||
		env.Data.ArchivedAt != "2026-12-18T15:04:05+08:00" ||
		env.Data.DirName != "26HT112" || env.Data.Source != "rd-workbench" ||
		env.Data.Note != "" || env.Data.Decision != "" {
		t.Fatalf("data=%+v", env.Data)
	}
	wantURL := "https://files.workbench.nwbd.net/index.php/apps/files/?dir=" + url.QueryEscape("/项目/26HT112")
	if env.Data.FileURL != wantURL {
		t.Fatalf("fileUrl=%q want %q", env.Data.FileURL, wantURL)
	}
}

func TestArchiveWithoutDirOmitsFileURLButKeepsFields(t *testing.T) {
	env := BuildProjectArchived(ArchiveInput{
		ProjectID: "p2", ProjectCode: "P2", ProjectName: "无目录项目",
		NextcloudBase: "https://files.workbench.nwbd.net", NextcloudRoot: "项目", Now: fixedNow,
	})
	if env.Data.DirName != "" || env.Data.FileURL != "" {
		t.Fatalf("data=%+v", env.Data)
	}
	if env.Data.Source != DefaultArchiveSource {
		t.Fatalf("默认 source=%q", env.Data.Source)
	}
}

func TestProjectClosedEnvelope(t *testing.T) {
	env := BuildProjectClosed(ProjectClosedInput{
		ProjectID: "1024", ProjectCode: "26HT112", ProjectName: "课程考核管理系统",
		SenderStaffID: "staff-1", Now: fixedNow,
	})
	if env.EventKey != "project.closed:1024:20261218150405" {
		t.Fatalf("eventKey=%q", env.EventKey)
	}
	if env.Title != "项目已结束通知" {
		t.Fatalf("title=%q", env.Title)
	}
	if env.Content != "项目「课程考核管理系统（26HT112）」已完成全部阶段，状态变更为已结束。" {
		t.Fatalf("content=%q", env.Content)
	}
	if env.SenderStaffID != "staff-1" || env.Data.OccurredAt != "2026-12-18T15:04:05+08:00" {
		t.Fatalf("envelope=%+v", env)
	}
	raw, _ := env.Marshal()
	m := assertFixedEnvelope(t, raw)
	data := m["data"].(map[string]any)
	if data["projectCode"] != "26HT112" || data["archivedAt"] != "" || data["decision"] != "" {
		t.Fatalf("data=%v", data)
	}
}

func TestPriceCompareResultEnvelope(t *testing.T) {
	longNote := strings.Repeat("意", NoteMaxRunes+50)
	env := BuildPriceCompareResult(PriceCompareResultInput{
		EventKey: "cmp-XJ-2026-0001-r1", ProjectCode: "26HT112", ProjectName: "课程考核管理系统",
		Decision: DecisionOpinion, Note: "  " + longNote + "  ", SenderStaffID: "staff-9", Now: fixedNow,
	})
	if env.EventKey != "cmp-XJ-2026-0001-r1" {
		t.Fatalf("eventKey=%q", env.EventKey)
	}
	if env.Data.Decision != "opinion" {
		t.Fatalf("decision=%q", env.Data.Decision)
	}
	if len([]rune(env.Data.Note)) != NoteMaxRunes {
		t.Fatalf("note 应截断到 2000 字，实际 %d", len([]rune(env.Data.Note)))
	}
	if env.Data.Source != DefaultArchiveSource || env.SenderStaffID != "staff-9" {
		t.Fatalf("envelope=%+v", env)
	}

	agree := BuildPriceCompareResult(PriceCompareResultInput{
		EventKey: "cmp-2", ProjectCode: "P", ProjectName: "N",
		Decision: DecisionAgree, Note: "不应出现", Now: fixedNow,
	})
	if agree.Data.Decision != "agree" || agree.Data.Note != "" {
		t.Fatalf("agree data=%+v", agree.Data)
	}
	raw, _ := agree.Marshal()
	m := assertFixedEnvelope(t, raw)
	data := m["data"].(map[string]any)
	if data["fileUrl"] != "" || data["dirName"] != "" || data["archivedAt"] != "" {
		t.Fatalf("未使用字段应为空串：%v", data)
	}
}

func TestFormatISOAndKeyTime(t *testing.T) {
	utc := time.Date(2026, 12, 18, 7, 4, 5, 0, time.UTC)
	if got := FormatISO(utc); got != "2026-12-18T15:04:05+08:00" {
		t.Fatalf("FormatISO=%q", got)
	}
	if got := FormatKeyTime(utc); got != "20261218150405" {
		t.Fatalf("FormatKeyTime=%q", got)
	}
}

func TestValidateEnvelope(t *testing.T) {
	valid := NewEnvelope(EventQualityReviewRejected, "k", SenderQualityWorkbench, SenderQualityName, "", "t", "c", "", Data{ProjectCode: "P"}, fixedNow)
	if err := ValidateEnvelope(valid); err != nil {
		t.Fatalf("合法信封不应报错：%v", err)
	}
	cases := []Envelope{
		{EventKey: "k", EventType: "t", Data: Data{ProjectCode: "P"}},
		{MessageID: "m", EventType: "t", Data: Data{ProjectCode: "P"}},
		{MessageID: "m", EventKey: "k", EventType: "t"},
		{MessageID: "m", EventKey: "k", EventType: "t", Data: Data{ProjectCode: "P"}},
	}
	for i, env := range cases[:3] {
		if err := ValidateEnvelope(env); err == nil {
			t.Fatalf("用例 %d 应校验失败", i)
		}
	}
	if err := ValidateEnvelope(cases[3]); err != nil {
		t.Fatalf("第四个用例应为合法信封：%v", err)
	}
}
