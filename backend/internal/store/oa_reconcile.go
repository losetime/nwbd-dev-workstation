package store

import (
	"context"
	"sort"
	"strings"
)

// OAReconcileStaff 是总体只读花名册返回的在职研发人员（4 字段）。
type OAReconcileStaff struct {
	StaffID   string
	Name      string
	DeptID    string
	SubUnitID string
}

// OAReconcileResult 是每日账号对账摘要。
type OAReconcileResult struct {
	LocalTotal       int
	Matched          int
	Updated          int
	Disabled         int
	AlreadyDisabled  int
	RosterNotLocal   int
	DisabledNames    []string
	RosterNotLocalID []string
}

// ApplyOAReconcile 将研发部在职花名册与本地有 staff_id 的账号比对：
//   - 本地在职有 staff_id 但不在花名册（或 deptId 不是研发部）→ 软禁用（status='离职'），保留历史；
//   - 命中的更新姓名/部门/子单元/oa_synced_at（不动本地 job_type/level/title）；
//   - 花名册有但本地无 → 只返回列表用于日志，不自动创建（待首次登录/SSO 创建）。
func (s *Store) ApplyOAReconcile(ctx context.Context, roster []OAReconcileStaff) (OAReconcileResult, error) {
	result := OAReconcileResult{DisabledNames: []string{}, RosterNotLocalID: []string{}}
	eligible := make(map[string]OAReconcileStaff, len(roster))
	for _, item := range roster {
		staffID := strings.TrimSpace(item.StaffID)
		if staffID == "" || !IsOADept(item.DeptID) {
			continue
		}
		item.StaffID = staffID
		item.Name = strings.TrimSpace(item.Name)
		item.DeptID = strings.TrimSpace(item.DeptID)
		item.SubUnitID = strings.TrimSpace(item.SubUnitID)
		eligible[staffID] = item
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return result, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	type localRow struct {
		ID, Name, Dept, SubUnit, Status, StaffID string
	}
	rows, err := tx.Query(ctx, `
		SELECT id, name, COALESCE(dept, ''), COALESCE(sub_unit_id, ''), status, staff_id
		FROM app_user
		WHERE COALESCE(staff_id, '') <> ''
		ORDER BY id
		FOR UPDATE`)
	if err != nil {
		return result, err
	}
	locals := make([]localRow, 0, 64)
	for rows.Next() {
		var r localRow
		if err := rows.Scan(&r.ID, &r.Name, &r.Dept, &r.SubUnit, &r.Status, &r.StaffID); err != nil {
			rows.Close()
			return result, err
		}
		locals = append(locals, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return result, err
	}
	result.LocalTotal = len(locals)
	localByStaff := make(map[string]bool, len(locals))

	for _, local := range locals {
		staffID := strings.TrimSpace(local.StaffID)
		localByStaff[staffID] = true
		entry, ok := eligible[staffID]
		if !ok {
			if local.Status == "在职" {
				if _, err := tx.Exec(ctx, `UPDATE app_user SET status = '离职' WHERE id = $1`, local.ID); err != nil {
					return result, err
				}
				result.Disabled++
				result.DisabledNames = append(result.DisabledNames, local.Name)
			} else {
				result.AlreadyDisabled++
			}
			continue
		}
		result.Matched++
		nameChanged := strings.TrimSpace(local.Name) != entry.Name
		deptChanged := strings.TrimSpace(local.Dept) != entry.DeptID
		subChanged := strings.TrimSpace(local.SubUnit) != entry.SubUnitID
		statusChanged := local.Status != "在职"
		if nameChanged || deptChanged || subChanged || statusChanged {
			if _, err := tx.Exec(ctx, `
				UPDATE app_user SET name = $2, dept = $3, sub_unit_id = NULLIF($4, ''),
					status = '在职', oa_synced_at = now()
				WHERE id = $1`, local.ID, entry.Name, entry.DeptID, entry.SubUnitID); err != nil {
				return result, err
			}
			result.Updated++
		} else {
			if _, err := tx.Exec(ctx, `UPDATE app_user SET oa_synced_at = now() WHERE id = $1`, local.ID); err != nil {
				return result, err
			}
		}
	}

	notLocal := make([]string, 0)
	for staffID := range eligible {
		if !localByStaff[staffID] {
			notLocal = append(notLocal, staffID)
		}
	}
	sort.Strings(notLocal)
	result.RosterNotLocal = len(notLocal)
	result.RosterNotLocalID = notLocal

	if err := tx.Commit(ctx); err != nil {
		return result, err
	}
	return result, nil
}
