// Package wbmq 实现跨工作台 RabbitMQ 消息契约、事务性发件箱中继、消费者与死信处理。
package wbmq

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"
)

const (
	EventRDProjectArchived                = "rd.project.archived"
	EventRDProjectClosed                  = "rd.project.closed"
	EventRDPriceCompareResult             = "rd.price_compare.result"
	EventProcurementPriceCompareCompleted = "procurement.price_compare.completed"
	EventQualityReviewRejected            = "quality.review.rejected"

	SenderRDWorkbench          = "rd"
	SenderRDName               = "研发工作台"
	SenderProcurementWorkbench = "procurement"
	SenderProcurementName      = "采购部工作台"
	SenderQualityWorkbench     = "qa"
	SenderQualityLegacy        = "quality"
	SenderQualityName          = "质量部工作台"

	DecisionAgree   = "agree"
	DecisionOpinion = "opinion"

	DefaultQueueRD         = "nw-workbench-rd.events.queue"
	DefaultQueueQuality    = "nw-workbench-quality.events.queue"
	DefaultQueueGMO        = "nw-workbench-gmo.events.queue"
	DefaultQueueProduction = "nw-workbench-production.events.queue"
	DefaultQueueRDDLQ      = "nw-workbench-rd.events.dlq"

	DefaultArchiveSource = "rd-workbench"
	DefaultVHostDev      = "nw-workbench-dev"
	DefaultVHostProd     = "nw-workbench"

	NoteMaxRunes = 2000
)

// Recipient 是消息中的接收人，四个字段固定存在。
type Recipient struct {
	StaffID   string `json:"staffId"`
	Name      string `json:"name"`
	DeptID    string `json:"deptId"`
	Workbench string `json:"workbench"`
}

// Data 是固定 9 个字符串键的业务数据，字段顺序即 JSON 输出顺序。
type Data struct {
	ProjectCode string `json:"projectCode"`
	ProjectName string `json:"projectName"`
	OccurredAt  string `json:"occurredAt"`
	FileURL     string `json:"fileUrl"`
	DirName     string `json:"dirName"`
	Source      string `json:"source"`
	Note        string `json:"note"`
	Decision    string `json:"decision"`
	ArchivedAt  string `json:"archivedAt"`
}

// Envelope 是所有跨工作台事件的固定 12 字段信封，字段顺序即 JSON 输出顺序。
type Envelope struct {
	MessageID       string      `json:"messageId"`
	EventKey        string      `json:"eventKey"`
	EventType       string      `json:"eventType"`
	SenderWorkbench string      `json:"senderWorkbench"`
	SenderName      string      `json:"senderName"`
	SenderStaffID   string      `json:"senderStaffId"`
	Title           string      `json:"title"`
	Content         string      `json:"content"`
	Link            string      `json:"link"`
	CreatedAt       string      `json:"createdAt"`
	Recipients      []Recipient `json:"recipients"`
	Data            Data        `json:"data"`
}

// Normalize 保证 recipients 永远是数组（空时为 []），不会序列化为 null。
func (e Envelope) Normalize() Envelope {
	if e.Recipients == nil {
		e.Recipients = []Recipient{}
	}
	return e
}

// Marshal 按固定字段顺序输出消息 JSON。
func (e Envelope) Marshal() ([]byte, error) {
	return json.Marshal(e.Normalize())
}

// ParseEnvelope 解析一条消息 JSON。
func ParseEnvelope(raw []byte) (Envelope, error) {
	var env Envelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return Envelope{}, err
	}
	return env, nil
}

// NewEnvelope 构造一条标准信封；messageId 自动生成 UUID v4，recipients 为 []。
func NewEnvelope(eventType, eventKey, senderWorkbench, senderName, senderStaffID, title, content, link string, data Data, now time.Time) Envelope {
	if now.IsZero() {
		now = time.Now()
	}
	return Envelope{
		MessageID:       uuid.NewString(),
		EventKey:        eventKey,
		EventType:       eventType,
		SenderWorkbench: senderWorkbench,
		SenderName:      senderName,
		SenderStaffID:   senderStaffID,
		Title:           title,
		Content:         content,
		Link:            link,
		CreatedAt:       FormatISO(now),
		Recipients:      []Recipient{},
		Data:            data,
	}
}

var cstZone = time.FixedZone("CST", 8*60*60)

// FormatISO 输出带 +08:00 偏移的 ISO-8601 时间。
func FormatISO(t time.Time) string {
	return t.In(cstZone).Format("2006-01-02T15:04:05") + "+08:00"
}

// FormatKeyTime 输出事件幂等键中的 yyyyMMddHHmmss 时间（东八区）。
func FormatKeyTime(t time.Time) string {
	return t.In(cstZone).Format("20060102150405")
}

// TruncateRunes 按字符截断（去首尾空白），避免切在多字节字符中间。
func TruncateRunes(s string, max int) string {
	s = strings.TrimSpace(s)
	if max <= 0 {
		return s
	}
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	return string(runes[:max])
}

// QueueOrDefault 队列名留空时回退到契约默认队列。
func QueueOrDefault(value, fallback string) string {
	if v := strings.TrimSpace(value); v != "" {
		return v
	}
	return fallback
}

// ArchiveFileURL 按既有规则拼 Nextcloud 项目目录地址。
func ArchiveFileURL(nextcloudBase, nextcloudRoot, dirName string) string {
	dirName = strings.TrimSpace(dirName)
	base := strings.TrimRight(strings.TrimSpace(nextcloudBase), "/")
	if dirName == "" || base == "" {
		return ""
	}
	root := strings.Trim(strings.TrimSpace(nextcloudRoot), "/")
	if root == "" {
		root = "项目"
	}
	dir := "/" + root + "/" + dirName
	return base + "/index.php/apps/files/?dir=" + url.QueryEscape(dir)
}

// ArchiveInput 构造 rd.project.archived 消息的输入。
type ArchiveInput struct {
	ProjectID     string
	ProjectCode   string
	ProjectName   string
	DirName       string
	Source        string
	SenderStaffID string
	NextcloudBase string
	NextcloudRoot string
	Now           time.Time
}

// BuildProjectArchived 构造项目归档通知（研发 → 质量）。
func BuildProjectArchived(in ArchiveInput) Envelope {
	now := in.Now
	if now.IsZero() {
		now = time.Now()
	}
	ts := FormatISO(now)
	dirName := strings.TrimSpace(in.DirName)
	source := strings.TrimSpace(in.Source)
	if source == "" {
		source = DefaultArchiveSource
	}
	eventKey := "archive:" + strings.TrimSpace(in.ProjectID) + ":" + FormatKeyTime(now)
	content := fmt.Sprintf("项目【%s %s】已结束，请查收归档资料。", in.ProjectCode, in.ProjectName)
	return NewEnvelope(
		EventRDProjectArchived, eventKey, SenderRDWorkbench, SenderRDName, in.SenderStaffID,
		"项目归档通知", content, "",
		Data{
			ProjectCode: in.ProjectCode,
			ProjectName: in.ProjectName,
			OccurredAt:  ts,
			FileURL:     ArchiveFileURL(in.NextcloudBase, in.NextcloudRoot, dirName),
			DirName:     dirName,
			Source:      source,
			ArchivedAt:  ts,
		},
		now,
	)
}

// ProjectClosedInput 构造 rd.project.closed 消息的输入。
type ProjectClosedInput struct {
	ProjectID     string
	ProjectCode   string
	ProjectName   string
	SenderStaffID string
	Now           time.Time
}

// BuildProjectClosed 构造项目已结束通知（研发 → 总经办）。
func BuildProjectClosed(in ProjectClosedInput) Envelope {
	now := in.Now
	if now.IsZero() {
		now = time.Now()
	}
	ts := FormatISO(now)
	eventKey := "project.closed:" + strings.TrimSpace(in.ProjectID) + ":" + FormatKeyTime(now)
	content := fmt.Sprintf("项目「%s（%s）」已完成全部阶段，状态变更为已结束。", in.ProjectName, in.ProjectCode)
	return NewEnvelope(
		EventRDProjectClosed, eventKey, SenderRDWorkbench, SenderRDName, in.SenderStaffID,
		"项目已结束通知", content, "",
		Data{
			ProjectCode: in.ProjectCode,
			ProjectName: in.ProjectName,
			OccurredAt:  ts,
		},
		now,
	)
}

// PriceCompareResultInput 构造 rd.price_compare.result 消息的输入。
type PriceCompareResultInput struct {
	EventKey      string
	ProjectCode   string
	ProjectName   string
	Decision      string
	Note          string
	Source        string
	SenderStaffID string
	Now           time.Time
}

// BuildPriceCompareResult 构造比价结果回传（研发 → 生产）。
func BuildPriceCompareResult(in PriceCompareResultInput) Envelope {
	now := in.Now
	if now.IsZero() {
		now = time.Now()
	}
	ts := FormatISO(now)
	decision := strings.ToLower(strings.TrimSpace(in.Decision))
	note := ""
	if decision == DecisionOpinion {
		note = TruncateRunes(in.Note, NoteMaxRunes)
	}
	source := strings.TrimSpace(in.Source)
	if source == "" {
		source = DefaultArchiveSource
	}
	title := "比价结果通知"
	content := fmt.Sprintf("项目【%s %s】比价结果：已同意。", in.ProjectCode, in.ProjectName)
	if decision == DecisionOpinion {
		content = fmt.Sprintf("项目【%s %s】比价结果：有意见，请按意见重新询价。", in.ProjectCode, in.ProjectName)
	}
	return NewEnvelope(
		EventRDPriceCompareResult, strings.TrimSpace(in.EventKey), SenderRDWorkbench, SenderRDName, in.SenderStaffID,
		title, content, "",
		Data{
			ProjectCode: in.ProjectCode,
			ProjectName: in.ProjectName,
			OccurredAt:  ts,
			Source:      source,
			Note:        note,
			Decision:    decision,
		},
		now,
	)
}

// ValidateEnvelope 校验信封通用必填字段（事件级校验由处理器继续完成）。
func ValidateEnvelope(env Envelope) error {
	if strings.TrimSpace(env.MessageID) == "" {
		return errors.New("缺少 messageId")
	}
	if strings.TrimSpace(env.EventKey) == "" {
		return errors.New("缺少 eventKey")
	}
	if strings.TrimSpace(env.EventType) == "" {
		return errors.New("缺少 eventType")
	}
	if strings.TrimSpace(env.Data.ProjectCode) == "" {
		return errors.New("缺少 data.projectCode")
	}
	return nil
}

// DeadLetter 是投递到死信队列的失败消息包装体。
type DeadLetter struct {
	FailedAt  string          `json:"failedAt"`
	Reason    string          `json:"reason"`
	Category  string          `json:"category"`
	Attempts  int             `json:"attempts"`
	EventType string          `json:"eventType"`
	EventKey  string          `json:"eventKey"`
	MessageID string          `json:"messageId"`
	Original  json.RawMessage `json:"original,omitempty"`
	RawBody   string          `json:"rawBody,omitempty"`
}

// ParseDeadLetter 解析死信队列中的失败消息包装体。
func ParseDeadLetter(raw []byte) (DeadLetter, error) {
	var letter DeadLetter
	if err := json.Unmarshal(raw, &letter); err != nil {
		return DeadLetter{}, err
	}
	return letter, nil
}
