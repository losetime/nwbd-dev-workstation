package wbmq

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// MessageKind 是研发队列入站消息的格式分类。
type MessageKind string

const (
	MessageKindFixed   MessageKind = "fixed"
	MessageKindGeneric MessageKind = "generic"
)

// ErrUnrecognizedMessage 表示 JSON 可解析，但既不是固定契约事件也不是通用工作台消息。
var ErrUnrecognizedMessage = errors.New("无法识别的消息格式：缺少 eventType 且 recipients 不是数组")

type messageShape struct {
	EventType  json.RawMessage `json:"eventType"`
	Recipients json.RawMessage `json:"recipients"`
}

// ClassifyMessage 按报文特征轻量分流：
//   - eventType 为非空字符串 → 固定契约事件；
//   - 否则 recipients 为 JSON 数组 → 通用工作台消息；
//   - 其余 → 无法识别。
//
// JSON 语法错误原样返回解析错误，供投递层按 malformed 处理。
func ClassifyMessage(raw []byte) (MessageKind, error) {
	var shape messageShape
	if err := json.Unmarshal(raw, &shape); err != nil {
		return "", err
	}
	if len(shape.EventType) > 0 {
		var eventType string
		if err := json.Unmarshal(shape.EventType, &eventType); err == nil && strings.TrimSpace(eventType) != "" {
			return MessageKindFixed, nil
		}
	}
	if len(shape.Recipients) > 0 {
		trimmed := bytes.TrimSpace(shape.Recipients)
		if len(trimmed) > 0 && trimmed[0] == '[' {
			return MessageKindGeneric, nil
		}
	}
	return "", ErrUnrecognizedMessage
}

// GenericRecipient 是通用工作台间消息中的收件人。与固定契约的 Recipient 独立建模。
type GenericRecipient struct {
	StaffID   string `json:"staffId"`
	Name      string `json:"name"`
	DeptID    string `json:"deptId"`
	Workbench string `json:"workbench"`
}

// GenericMessage 是质量部等外部工作台发送的通用工作台间消息：
// 无 eventType、无 data；eventKey/senderStaffId/link 为空时可省略；未知字段忽略。
type GenericMessage struct {
	MessageID       string             `json:"messageId"`
	EventKey        string             `json:"eventKey"`
	SenderWorkbench string             `json:"senderWorkbench"`
	SenderName      string             `json:"senderName"`
	SenderStaffID   string             `json:"senderStaffId"`
	Title           string             `json:"title"`
	Content         string             `json:"content"`
	Link            string             `json:"link"`
	CreatedAt       string             `json:"createdAt"`
	Recipients      []GenericRecipient `json:"recipients"`
}

// ParseGenericMessage 解析一条通用工作台间消息。
func ParseGenericMessage(raw []byte) (GenericMessage, error) {
	var msg GenericMessage
	if err := json.Unmarshal(raw, &msg); err != nil {
		return GenericMessage{}, err
	}
	return msg, nil
}

// ValidateGenericMessage 校验通用工作台间消息的必填字段。
// recipients 必须非空（在过滤 rd 收件人之前判断）；createdAt 只校验非空，时间解析尽力而为。
func ValidateGenericMessage(msg GenericMessage) error {
	if strings.TrimSpace(msg.MessageID) == "" {
		return errors.New("缺少 messageId")
	}
	if strings.TrimSpace(msg.SenderWorkbench) == "" {
		return errors.New("缺少 senderWorkbench")
	}
	if strings.TrimSpace(msg.SenderName) == "" {
		return errors.New("缺少 senderName")
	}
	if strings.TrimSpace(msg.Title) == "" {
		return errors.New("缺少 title")
	}
	if strings.TrimSpace(msg.CreatedAt) == "" {
		return errors.New("缺少 createdAt")
	}
	if len(msg.Recipients) == 0 {
		return errors.New("缺少 recipients")
	}
	return nil
}

// FilterRDRecipients 只保留研发工作台可接收的收件人：
// workbench 为空或等于 rd（忽略大小写），且 staffId 非空。
func FilterRDRecipients(recipients []GenericRecipient) []GenericRecipient {
	out := make([]GenericRecipient, 0, len(recipients))
	for _, r := range recipients {
		staffID := strings.TrimSpace(r.StaffID)
		if staffID == "" {
			continue
		}
		workbench := strings.TrimSpace(r.Workbench)
		if workbench != "" && !strings.EqualFold(workbench, "rd") {
			continue
		}
		r.StaffID = staffID
		r.Workbench = workbench
		out = append(out, r)
	}
	return out
}

// ParseGenericSentAt 尽力解析 createdAt 为业务时间；字段为空或格式非法时返回 nil（落库 sent_at 为空）。
func ParseGenericSentAt(raw string) *time.Time {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil
	}
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return nil
	}
	return &t
}
