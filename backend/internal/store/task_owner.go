package store

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"
)

// TaskOwner 任务负责人解析结果。
type TaskOwner struct {
	ID      string
	JobType string
	Name    string
	// Role 展示与下发共用的岗位口径：
	// 执行配置指定的人 → 空（不记“按岗位自动派单”）；默认岗位解析成功 → 该岗位。
	Role string
	// Resolved 表示已由执行配置或默认岗位解析出负责人。
	Resolved bool
	// Missing 表示配置了默认岗位，但项目里没有该岗位的参与中成员。
	Missing bool
}

// ResolveTaskOwner 解析任务在某项目的负责人。
//
// 规则与 worker 的 resolveTaskAssignment 前两级完全一致（同一份实现，避免两处漂移）：
//  1. 执行配置（project_task_rule）手动指定的人，且必须仍是本项目参与中成员；
//  2. 任务类型默认岗位的第一位参与中成员；
//
// 两者都没有时 Resolved/Missing 均为 false，由调用方决定兜底（下发走自动派单 / 项目经理，
// 展示走 PrimaryProjectManager）。跨阶段下发与其执行路径都是 autoAssign=false，
// 所以“提议展示的负责人”与“批准后实际下发的负责人”结果一致。
func (s *Store) ResolveTaskOwner(ctx context.Context, projectID, stage, taskTypeCode string) (TaskOwner, error) {
	tt, err := s.GetTaskType(ctx, taskTypeCode)
	if err != nil {
		return TaskOwner{}, err
	}
	if tt == nil {
		return TaskOwner{}, nil
	}
	role := tt.DefaultProjectRole

	// 1) 执行配置手动指定的人优先
	_, ruleOwner := s.ResolveTaskRule(ctx, projectID, stage, taskTypeCode)
	if ruleOwner != "" {
		person, err := s.GetPerson(ctx, ruleOwner)
		if err != nil {
			return TaskOwner{}, err
		}
		if person != nil {
			member, err := s.IsProjectMember(ctx, projectID, person.ID)
			if err != nil {
				return TaskOwner{}, err
			}
			if member {
				return TaskOwner{ID: person.ID, JobType: person.JobType, Name: person.Name, Resolved: true}, nil
			}
		}
	}

	// 2) 默认岗位的第一位参与中成员
	if role != "" {
		member, err := s.FirstMemberByRole(ctx, projectID, role)
		if err != nil {
			return TaskOwner{}, err
		}
		if member == nil {
			return TaskOwner{Role: role, Missing: true}, nil
		}
		return TaskOwner{
			ID: member.UserID, JobType: member.JobType, Name: member.Name,
			Role: role, Resolved: true,
		}, nil
	}
	return TaskOwner{}, nil
}

// PrimaryProjectManager 主项目经理；没有主 PM 时取任一参与中项目经理。
// 与 worker 的 pickOwner 前两段一致，用于提议展示的兜底负责人。
func (s *Store) PrimaryProjectManager(ctx context.Context, projectID string) (*Member, error) {
	row := s.pool.QueryRow(ctx, `
		SELECT m.id, m.user_id, u.name, u.job_type, COALESCE(u.title, ''),
		       m.project_role, m.allocation, m.status, m.is_primary, m.joined_at, m.left_at
		FROM project_member m JOIN app_user u ON u.id = m.user_id
		WHERE m.project_id = $1 AND m.status = '参与中' AND m.project_role = '项目经理'
		ORDER BY m.is_primary DESC, m.joined_at NULLS LAST, u.name
		LIMIT 1`, projectID)
	var m Member
	err := row.Scan(&m.ID, &m.UserID, &m.Name, &m.JobType, &m.Title,
		&m.ProjectRole, &m.Allocation, &m.Status, &m.IsPrimary, &m.JoinedAt, &m.LeftAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &m, nil
}

// CrossStageIssueReason 跨阶段下发提议的说明文案。
// 创建提议与展示提议共用这一份，保证“提议上写的负责人”与“批准后实际下发的负责人”一致。
func CrossStageIssueReason(stage, role, ownerName string) string {
	reason := "前置任务已完成，任务属于后续「" + stage + "」阶段"
	switch {
	case ownerName == "" && role != "":
		reason += "，「" + role + "」岗位暂无成员"
	case role != "":
		reason += "，将由「" + role + "」岗位的 " + ownerName + " 负责"
	case ownerName != "":
		reason += "，默认负责人 " + ownerName
	}
	return reason + "，是否现在下发？"
}

// CurrentProposalOwner 按当前配置重新解析跨阶段下发提议的负责人并生成说明文案。
// payload 里存的是提议创建时的快照，人员 / 执行配置改过之后展示要用当前值；
// payload 不含任务类型（或任务类型已删除）时返回空字符串，调用方保留原文案。
func (s *Store) CurrentProposalOwner(ctx context.Context, projectID string, payload []byte) (reason, ownerName string, err error) {
	var p struct {
		Stage        string `json:"stage"`
		TaskTypeCode string `json:"task_type_code"`
	}
	if len(payload) == 0 || json.Unmarshal(payload, &p) != nil || p.TaskTypeCode == "" {
		return "", "", nil
	}
	owner, err := s.ResolveTaskOwner(ctx, projectID, p.Stage, p.TaskTypeCode)
	if err != nil {
		return "", "", err
	}
	name := owner.Name
	if !owner.Resolved && !owner.Missing {
		// 没有执行配置也没有默认岗位：与下发一致，兜底到项目经理
		pm, pmErr := s.PrimaryProjectManager(ctx, projectID)
		if pmErr != nil {
			return "", "", pmErr
		}
		if pm != nil {
			name = pm.Name
		}
	}
	return CrossStageIssueReason(p.Stage, owner.Role, name), name, nil
}
