// Package org 负责组织与人员：钉钉通讯录同步、岗位映射、权限计算。
package org

import (
	"context"
	"fmt"
	"log/slog"

	"nwbd-dev-workstation/internal/dingtalk"
	"nwbd-dev-workstation/internal/domain"
	"nwbd-dev-workstation/internal/store"
)

// Service 组织与人员服务。
type Service struct {
	store  *store.Store
	client *dingtalk.Client
	log    *slog.Logger
}

// NewService 构造服务。
func NewService(st *store.Store, client *dingtalk.Client, log *slog.Logger) *Service {
	return &Service{store: st, client: client, log: log}
}

// SyncResult 是一次通讯录同步的结果。
type SyncResult struct {
	Total  int `json:"total"`
	Synced int `json:"synced"`
	Left   int `json:"left"`
}

// Sync 按钉钉通讯录全量快照更新人员底表。
//
// 本次返回的人员全部更新为「在职」；本地有钉钉账号但本次未返回的人员
// 视为已离职，置为「离职」（不物理删除，避免项目/任务历史外键失效）。
func (s *Service) Sync(ctx context.Context) (SyncResult, error) {
	users, err := s.client.Directory(ctx)
	if err != nil {
		return SyncResult{}, err
	}
	if len(users) == 0 {
		return SyncResult{}, fmt.Errorf("钉钉通讯录返回为空，已跳过同步")
	}

	result := SyncResult{Total: len(users)}
	activeIDs := make([]string, 0, len(users))
	for _, u := range users {
		activeIDs = append(activeIDs, u.UserID)
		person := store.Person{
			ID:             store.NewID(),
			DingTalkUserID: u.UserID,
			UnionID:        u.UnionID,
			Name:           u.Name,
			Title:          u.Title,
			Dept:           u.Dept,
			DeptID:         u.DeptID,
			Avatar:         u.Avatar,
			JobType:        domain.JobTypeForTitle(u.Title),
			Status:         "在职",
		}
		if _, err := s.store.UpsertPerson(ctx, person); err != nil {
			s.log.Warn("写入人员失败", "user", u.Name, "error", err)
			continue
		}
		result.Synced++
	}

	leftNames, err := s.store.MarkMissingPeopleLeft(ctx, activeIDs)
	if err != nil {
		return result, fmt.Errorf("标记离职人员失败: %w", err)
	}
	result.Left = len(leftNames)

	// 至少要有部门经理，否则系统没人能管
	s.log.Info("通讯录同步完成", "total", result.Total, "synced", result.Synced,
		"left", result.Left, "left_names", leftNames)
	return result, nil
}
