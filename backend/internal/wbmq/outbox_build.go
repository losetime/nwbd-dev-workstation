package wbmq

import (
	"time"

	"nwbd-dev-workstation/internal/store"
)

// OutboxForEnvelope 把已构造好的信封转成发件箱插入记录。
func OutboxForEnvelope(env Envelope, targetQueue string) (store.OutboxInsert, error) {
	raw, err := env.Marshal()
	if err != nil {
		return store.OutboxInsert{}, err
	}
	return store.OutboxInsert{
		EventKey:    env.EventKey,
		EventType:   env.EventType,
		TargetQueue: targetQueue,
		Payload:     raw,
	}, nil
}

// ProjectEndedOutboxInput 是项目结束（归档 + 总经办通知）发件箱消息的构造参数。
type ProjectEndedOutboxInput struct {
	ProjectID     string
	ProjectCode   string
	ProjectName   string
	DirName       string
	Source        string
	SenderStaffID string
	NextcloudBase string
	NextcloudRoot string
	QualityQueue  string
	GMOQueue      string
	Now           time.Time
}

// BuildProjectEndedOutbox 构造项目结束时发往质量部与总经办的两条消息。
func BuildProjectEndedOutbox(in ProjectEndedOutboxInput) ([]store.OutboxInsert, error) {
	archive := BuildProjectArchived(ArchiveInput{
		ProjectID:     in.ProjectID,
		ProjectCode:   in.ProjectCode,
		ProjectName:   in.ProjectName,
		DirName:       in.DirName,
		Source:        in.Source,
		SenderStaffID: in.SenderStaffID,
		NextcloudBase: in.NextcloudBase,
		NextcloudRoot: in.NextcloudRoot,
		Now:           in.Now,
	})
	closed := BuildProjectClosed(ProjectClosedInput{
		ProjectID:     in.ProjectID,
		ProjectCode:   in.ProjectCode,
		ProjectName:   in.ProjectName,
		SenderStaffID: in.SenderStaffID,
		Now:           in.Now,
	})
	archiveRow, err := OutboxForEnvelope(archive, QueueOrDefault(in.QualityQueue, DefaultQueueQuality))
	if err != nil {
		return nil, err
	}
	closedRow, err := OutboxForEnvelope(closed, QueueOrDefault(in.GMOQueue, DefaultQueueGMO))
	if err != nil {
		return nil, err
	}
	return []store.OutboxInsert{archiveRow, closedRow}, nil
}
