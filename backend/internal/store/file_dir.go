package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// FileDir 是项目在 Nextcloud 上的目录状态。
//
// 目录内容以 Nextcloud 为准，本表只是派生状态与评论幂等标记。
type FileDir struct {
	ProjectID    string
	DirName      string
	Status       string
	LastError    string
	CommentedDir string
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

// FileDir 读取项目目录状态；不存在时返回 (nil, nil)。
func (s *Store) FileDir(ctx context.Context, projectID string) (*FileDir, error) {
	var f FileDir
	err := s.pool.QueryRow(ctx, `
		SELECT project_id, dir_name, status, COALESCE(last_error, ''), commented_dir,
		       created_at, updated_at
		FROM project_file_dir WHERE project_id = $1`, projectID).Scan(
		&f.ProjectID, &f.DirName, &f.Status, &f.LastError, &f.CommentedDir, &f.CreatedAt, &f.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &f, nil
}

// UpsertFileDir 写入目录名与状态（幂等）。
func (s *Store) UpsertFileDir(ctx context.Context, projectID, dirName, status, lastError string) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO project_file_dir (project_id, dir_name, status, last_error, updated_at)
		VALUES ($1, $2, $3, NULLIF($4, ''), now())
		ON CONFLICT (project_id) DO UPDATE SET
			dir_name = EXCLUDED.dir_name,
			status = EXCLUDED.status,
			last_error = EXCLUDED.last_error,
			updated_at = now()`, projectID, dirName, status, lastError)
	return err
}

// SetFileDirComment 记录已回写评论的目录名。
func (s *Store) SetFileDirComment(ctx context.Context, projectID, commentedDir string) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE project_file_dir SET commented_dir = $2, updated_at = now()
		WHERE project_id = $1`, projectID, commentedDir)
	return err
}

// SetProjectCodeIfEmpty 在项目代号为空时补上（审批后补填代号的场景）。
func (s *Store) SetProjectCodeIfEmpty(ctx context.Context, projectID, code string) error {
	if code == "" {
		return nil
	}
	_, err := s.pool.Exec(ctx, `
		UPDATE project SET code = $2, updated_at = now()
		WHERE id = $1 AND code = ''`, projectID, code)
	return err
}
