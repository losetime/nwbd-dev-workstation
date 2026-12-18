package store

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// ErrOAIdentityConflict 表示总体 staffId / dingtalkUserId 与本地账号绑定冲突。
// 出现冲突时拒绝自动合并/改绑，由管理员人工处理。
var ErrOAIdentityConflict = errors.New("总体身份与本地账号冲突")

// OAIdentityInput 是 exchange / identity/resolve 返回身份映射到本地的输入。
type OAIdentityInput struct {
	StaffID          string
	Name             string
	Dept             string
	SubUnitID        string
	RoleIDs          []string
	CapabilitiesJSON []byte
	DingtalkUserID   string
	// JobType 仅新建本地用户时使用；已有用户的本地 job_type/level/title 永不覆盖。
	JobType string
}

// FindPersonByStaffID 按总体 staff_id 查找本地用户（含离职）。
func (s *Store) FindPersonByStaffID(ctx context.Context, staffID string) (*Person, error) {
	staffID = strings.TrimSpace(staffID)
	if staffID == "" {
		return nil, nil
	}
	row := s.pool.QueryRow(ctx, `SELECT `+personColumnList+` FROM app_user WHERE staff_id = $1`, staffID)
	p, err := scanPerson(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &p, nil
}

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

// LinkOrCreateOAUser 按总体身份关联/创建本地账号（SSO exchange 与钉钉 resolve 共用）。
//
// 规则：
//   - 优先按 staff_id 匹配本地账号；匹配到则覆盖 name/dept/sub_unit_id/role_ids/oa_capabilities/oa_synced_at，
//     回填 dingtalk_userid，重新启用（在职）；不动本地 job_type/level/title。
//   - staff_id 未匹配但 dingtalk_userid 匹配本地旧账号且其 staff_id 为空 → 绑定 staff_id（存量账号迁移）。
//   - staff_id 与 dingtalk_userid 分别命中不同本地账号 → 返回 ErrOAIdentityConflict，不自动合并/改绑。
//   - 都没有 → 新建本地账号（dingtalk_userid 可为 NULL），初始 job_type 取入参或“其他”。
func (s *Store) LinkOrCreateOAUser(ctx context.Context, in OAIdentityInput) (Person, error) {
	staffID := strings.TrimSpace(in.StaffID)
	dingID := strings.TrimSpace(in.DingtalkUserID)
	name := strings.TrimSpace(in.Name)
	dept := strings.TrimSpace(in.Dept)
	subUnit := strings.TrimSpace(in.SubUnitID)
	if staffID == "" {
		return Person{}, fmt.Errorf("%w：缺少 staffId", ErrOAIdentityConflict)
	}
	roleIDs := in.RoleIDs
	if roleIDs == nil {
		roleIDs = []string{}
	}
	capsJSON := strings.TrimSpace(string(in.CapabilitiesJSON))
	if capsJSON == "" {
		capsJSON = "[]"
	}
	jobType := strings.TrimSpace(in.JobType)
	if jobType == "" {
		jobType = "其他"
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Person{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var staffUserID string
	err = tx.QueryRow(ctx, `SELECT id FROM app_user WHERE staff_id = $1 FOR UPDATE`, staffID).Scan(&staffUserID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return Person{}, err
	}
	staffFound := err == nil && staffUserID != ""

	var dingUserID string
	if dingID != "" {
		err = tx.QueryRow(ctx, `SELECT id FROM app_user WHERE dingtalk_userid = $1 FOR UPDATE`, dingID).Scan(&dingUserID)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return Person{}, err
		}
	}
	dingFound := dingID != "" && err == nil && dingUserID != ""

	var row pgx.Row
	switch {
	case staffFound:
		if dingFound && dingUserID != staffUserID {
			return Person{}, fmt.Errorf("%w：staffId %s 已绑定本地账号 %s，钉钉账号 %s 已绑定本地账号 %s，请管理员人工处理",
				ErrOAIdentityConflict, staffID, staffUserID, dingID, dingUserID)
		}
		row = tx.QueryRow(ctx, `
			UPDATE app_user SET
				name = $2,
				dept = $3,
				sub_unit_id = NULLIF($4, ''),
				role_ids = $5,
				oa_capabilities = $6::jsonb,
				oa_synced_at = now(),
				dingtalk_userid = COALESCE(NULLIF($7, ''), dingtalk_userid),
				status = '在职',
				last_login_at = now()
			WHERE id = $1
			RETURNING `+personColumnList,
			staffUserID, name, dept, subUnit, roleIDs, capsJSON, dingID)
	case dingFound:
		var existingStaffID string
		if err := tx.QueryRow(ctx, `SELECT COALESCE(staff_id, '') FROM app_user WHERE id = $1 FOR UPDATE`, dingUserID).Scan(&existingStaffID); err != nil {
			return Person{}, err
		}
		if strings.TrimSpace(existingStaffID) != "" && strings.TrimSpace(existingStaffID) != staffID {
			return Person{}, fmt.Errorf("%w：钉钉账号 %s 已绑定本地账号 %s（staffId=%s），与本次 staffId=%s 不一致，请管理员人工处理",
				ErrOAIdentityConflict, dingID, dingUserID, existingStaffID, staffID)
		}
		row = tx.QueryRow(ctx, `
			UPDATE app_user SET
				staff_id = $2,
				name = $3,
				dept = $4,
				sub_unit_id = NULLIF($5, ''),
				role_ids = $6,
				oa_capabilities = $7::jsonb,
				oa_synced_at = now(),
				status = '在职',
				last_login_at = now()
			WHERE id = $1
			RETURNING `+personColumnList,
			dingUserID, staffID, name, dept, subUnit, roleIDs, capsJSON)
	default:
		row = tx.QueryRow(ctx, `
			INSERT INTO app_user (
				id, dingtalk_userid, name, dept, job_type, status,
				staff_id, sub_unit_id, role_ids, oa_capabilities, oa_synced_at, last_login_at
			) VALUES (
				$1, NULLIF($2, ''), $3, $4, $5, '在职',
				$6, NULLIF($7, ''), $8, $9::jsonb, now(), now()
			)
			RETURNING `+personColumnList,
			NewID(), dingID, name, dept, jobType, staffID, subUnit, roleIDs, capsJSON)
	}
	p, err := scanPerson(row)
	if err != nil {
		if isUniqueViolation(err) {
			return Person{}, fmt.Errorf("%w：staffId 或钉钉账号已存在，请管理员人工处理", ErrOAIdentityConflict)
		}
		return Person{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		if isUniqueViolation(err) {
			return Person{}, fmt.Errorf("%w：staffId 或钉钉账号已存在，请管理员人工处理", ErrOAIdentityConflict)
		}
		return Person{}, err
	}
	// 账号已关联 staff_id：尽力补发此前因未匹配本地账号而挂起的通用工作台消息通知；
	// 补发失败不影响登录/关联结果，历史未通知记录可在下次登录继续重试。
	_, _ = s.DeliverPendingWorkbenchNotificationsForStaff(ctx, staffID)
	return p, nil
}

// UpdateOALoginDingTalkID 回填钉钉 userid（用于 resolve 返回 dingtalkUserId 为空时使用扫码 userid）。
// 若该 userid 已被其它本地账号占用则返回冲突。
func (s *Store) UpdateOALoginDingTalkID(ctx context.Context, userID, dingID string) (Person, error) {
	dingID = strings.TrimSpace(dingID)
	if dingID == "" {
		p, err := s.GetPerson(ctx, userID)
		if err != nil || p == nil {
			return Person{}, err
		}
		return *p, nil
	}
	var otherID string
	err := s.pool.QueryRow(ctx, `SELECT id FROM app_user WHERE dingtalk_userid = $1`, dingID).Scan(&otherID)
	if err == nil && otherID != "" && otherID != userID {
		return Person{}, fmt.Errorf("%w：钉钉账号 %s 已绑定其他本地账号 %s", ErrOAIdentityConflict, dingID, otherID)
	}
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return Person{}, err
	}
	row := s.pool.QueryRow(ctx, `
		UPDATE app_user SET dingtalk_userid = $2 WHERE id = $1
		RETURNING `+personColumnList, userID, dingID)
	p, err := scanPerson(row)
	if err != nil {
		if isUniqueViolation(err) {
			return Person{}, fmt.Errorf("%w：钉钉账号 %s 已绑定其他本地账号", ErrOAIdentityConflict, dingID)
		}
		return Person{}, err
	}
	return p, nil
}

// OAResourceOwner 解析权限 check 需要的资源归属（项目 ID 与负责人用户 ID）。
// kind 支持 project / task / risk / issue / change；资源不存在时返回空串。
func (s *Store) OAResourceOwner(ctx context.Context, kind, id string) (projectID, ownerUserID, createdBy string, err error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return "", "", "", nil
	}
	var row pgx.Row
	switch kind {
	case "project":
		row = s.pool.QueryRow(ctx, `
			SELECT $1::text,
			       COALESCE((SELECT m.user_id FROM project_member m
			                 WHERE m.project_id = p.id AND m.status = '参与中' AND m.project_role = '项目经理'
			                 ORDER BY m.joined_at, m.id LIMIT 1), ''),
			       COALESCE((SELECT m.user_id FROM project_member m
			                 WHERE m.project_id = p.id AND m.status = '参与中' AND m.project_role = '项目经理'
			                 ORDER BY m.joined_at, m.id LIMIT 1), '')
			FROM project p WHERE p.id = $1 AND p.deleted_at IS NULL`, id)
	case "task":
		row = s.pool.QueryRow(ctx, `
			SELECT project_id, COALESCE(owner_id, ''), COALESCE(created_by, '') FROM task WHERE id = $1`, id)
	case "risk":
		row = s.pool.QueryRow(ctx, `
			SELECT project_id, COALESCE(owner_id, ''), COALESCE(owner_id, '') FROM risk WHERE id = $1`, id)
	case "issue":
		row = s.pool.QueryRow(ctx, `
			SELECT project_id, COALESCE(reporter_id, ''), COALESCE(reporter_id, '') FROM issue WHERE id = $1`, id)
	case "change":
		row = s.pool.QueryRow(ctx, `
			SELECT project_id, COALESCE(applicant_id, ''), COALESCE(applicant_id, '') FROM change WHERE id = $1`, id)
	default:
		return "", "", "", nil
	}
	err = row.Scan(&projectID, &ownerUserID, &createdBy)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", "", nil
	}
	if err != nil {
		return "", "", "", err
	}
	return projectID, ownerUserID, createdBy, nil
}

// OAUserErrorText 统一去掉用户可能误填的空白并限制日志长度。
func OAUserErrorText(err error) string {
	if err == nil {
		return ""
	}
	text := strings.TrimSpace(err.Error())
	return truncateText(text, 500)
}
