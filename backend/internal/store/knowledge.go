package store

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"time"
	"unicode"
)

// KnowledgeDoc 是项目知识库里的一份资料。
type KnowledgeDoc struct {
	ID         string
	ProjectID  string
	SourceType string
	SourceID   string
	Title      string
	Content    string
	Metadata   []byte
	Chunks     int
	CreatedAt  time.Time
	UpdatedAt  time.Time
}

// KnowledgeInput 写入一份资料。
type KnowledgeInput struct {
	ProjectID  string
	SourceType string
	SourceID   string
	Title      string
	Content    string
	Metadata   map[string]any
}

// KnowledgeHit 是一次检索命中的知识块。
type KnowledgeHit struct {
	DocID      string
	Title      string
	SourceType string
	SourceID   string
	Content    string
	Score      int
	UpdatedAt  time.Time
}

// IndexKnowledge 写入/覆盖一份资料，并按段落切块。
func (s *Store) IndexKnowledge(ctx context.Context, in KnowledgeInput) error {
	content := strings.TrimSpace(in.Content)
	if content == "" {
		content = in.Title
	}
	if len([]rune(content)) > 200000 {
		content = string([]rune(content)[:200000])
	}
	meta, _ := json.Marshal(in.Metadata)
	if len(meta) == 0 {
		meta = []byte("{}")
	}
	title := strings.TrimSpace(in.Title)
	if title == "" {
		title = in.SourceType
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var docID string
	err = tx.QueryRow(ctx, `
		INSERT INTO knowledge_doc (id, project_id, source_type, source_id, title, content, metadata)
		VALUES ($1, $2, $3, $4, $5, $6, $7::jsonb)
		ON CONFLICT (project_id, source_type, source_id) DO UPDATE SET
			title = EXCLUDED.title,
			content = EXCLUDED.content,
			metadata = EXCLUDED.metadata,
			updated_at = now()
		RETURNING id`,
		NewID(), in.ProjectID, in.SourceType, in.SourceID, title, content, string(meta)).Scan(&docID)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM knowledge_chunk WHERE doc_id = $1`, docID); err != nil {
		return err
	}
	for i, chunk := range chunkContent(content, 800) {
		if _, err := tx.Exec(ctx, `
			INSERT INTO knowledge_chunk (id, doc_id, project_id, chunk_index, content)
			VALUES ($1, $2, $3, $4, $5)`, NewID(), docID, in.ProjectID, i, chunk); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// chunkContent 按空行切块，超长段落按字符截断。
func chunkContent(content string, max int) []string {
	content = strings.ReplaceAll(content, "\r\n", "\n")
	parts := strings.Split(content, "\n\n")
	chunks := make([]string, 0, len(parts))
	var b strings.Builder
	flush := func() {
		if strings.TrimSpace(b.String()) != "" {
			chunks = append(chunks, strings.TrimSpace(b.String()))
		}
		b.Reset()
	}
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		for len([]rune(part)) > max {
			r := []rune(part)
			if b.Len() > 0 {
				flush()
			}
			chunks = append(chunks, string(r[:max]))
			part = string(r[max:])
		}
		if b.Len() > 0 && len([]rune(b.String()))+len([]rune(part))+2 > max {
			flush()
		}
		if b.Len() > 0 {
			b.WriteString("\n\n")
		}
		b.WriteString(part)
	}
	flush()
	return chunks
}

// ListKnowledgeDocs 项目的知识资料（含块数）。
func (s *Store) ListKnowledgeDocs(ctx context.Context, projectID string, limit int) ([]KnowledgeDoc, error) {
	if limit <= 0 || limit > 200 {
		limit = 80
	}
	rows, err := s.pool.Query(ctx, `
		SELECT d.id, d.project_id, d.source_type, d.source_id, d.title,
			(SELECT count(*) FROM knowledge_chunk c WHERE c.doc_id = d.id),
			d.metadata, d.created_at, d.updated_at
		FROM knowledge_doc d
		WHERE d.project_id = $1
		ORDER BY d.updated_at DESC LIMIT $2`, projectID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]KnowledgeDoc, 0, limit)
	for rows.Next() {
		var d KnowledgeDoc
		if err := rows.Scan(&d.ID, &d.ProjectID, &d.SourceType, &d.SourceID, &d.Title,
			&d.Chunks, &d.Metadata, &d.CreatedAt, &d.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// SearchKnowledge 按关键词在项目知识库里检索，返回带来源的片段。
func (s *Store) SearchKnowledge(ctx context.Context, projectID, query string, limit int) ([]KnowledgeHit, error) {
	if limit <= 0 || limit > 50 {
		limit = 8
	}
	rows, err := s.pool.Query(ctx, `
		SELECT c.id, c.content, d.title, d.source_type, d.source_id, d.updated_at
		FROM knowledge_chunk c JOIN knowledge_doc d ON d.id = c.doc_id
		WHERE c.project_id = $1
		ORDER BY d.updated_at DESC LIMIT 2000`, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	terms := queryTerms(query)
	hits := make([]KnowledgeHit, 0, 16)
	for rows.Next() {
		var id, content, title, sourceType, sourceID string
		var updated time.Time
		if err := rows.Scan(&id, &content, &title, &sourceType, &sourceID, &updated); err != nil {
			return nil, err
		}
		score := 0
		if len(terms) == 0 {
			score = 1
		}
		for _, term := range terms {
			score += strings.Count(content, term) * 2
			if strings.Contains(title, term) {
				score += 6
			}
		}
		if score <= 0 {
			continue
		}
		hits = append(hits, KnowledgeHit{
			DocID: id, Title: title, SourceType: sourceType, SourceID: sourceID,
			Content: truncateRunes(content, 700), Score: score, UpdatedAt: updated,
		})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sort.SliceStable(hits, func(i, j int) bool {
		if hits[i].Score != hits[j].Score {
			return hits[i].Score > hits[j].Score
		}
		return hits[i].UpdatedAt.After(hits[j].UpdatedAt)
	})
	if len(hits) > limit {
		hits = hits[:limit]
	}
	return hits, nil
}

// queryTerms 生成检索词：中文加二元组，英文按整词，去重。
func queryTerms(query string) []string {
	query = strings.TrimSpace(query)
	if query == "" {
		return nil
	}
	seen := map[string]bool{}
	out := make([]string, 0, 24)
	add := func(term string) {
		term = strings.TrimSpace(term)
		if len([]rune(term)) < 2 || seen[term] {
			return
		}
		seen[term] = true
		out = append(out, term)
	}
	var token []rune
	flush := func() {
		if len(token) == 0 {
			return
		}
		runes := append([]rune(nil), token...)
		token = token[:0]
		add(string(runes))
		if len(runes) > 2 {
			for i := 0; i+1 < len(runes); i++ {
				add(string(runes[i : i+2]))
			}
		}
	}
	for _, r := range query {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			token = append(token, r)
			continue
		}
		flush()
	}
	flush()
	if len(out) > 24 {
		out = out[:24]
	}
	return out
}

func truncateRunes(s string, max int) string {
	s = strings.TrimSpace(s)
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "…"
}

// EvalSummary 是质量与成本看板数据。
type EvalSummary struct {
	ReviewTotal   int
	ReviewPassed  int
	ReviewRework  int
	RunTotal      int
	RunSuccess    int
	RunFailed     int
	Tokens        int64
	CostUSD       float64
	GateTotal     int
	GatePassed    int
	DecisionTotal int
	DecisionAuto  int
	TaskDone      int
	TaskOnTime    int
}

// GetEvalSummary 汇总复核、执行、门禁、决策与任务完成情况。
func (s *Store) GetEvalSummary(ctx context.Context) (EvalSummary, error) {
	var e EvalSummary
	if err := s.pool.QueryRow(ctx, `
		SELECT count(*),
			count(*) FILTER (WHERE verdict = '通过'),
			count(*) FILTER (WHERE verdict = '返工')
		FROM review`).Scan(&e.ReviewTotal, &e.ReviewPassed, &e.ReviewRework); err != nil {
		return e, err
	}
	if err := s.pool.QueryRow(ctx, `
		SELECT count(*),
			count(*) FILTER (WHERE status = '成功'),
			count(*) FILTER (WHERE status = '失败'),
			COALESCE(sum(prompt_tokens + completion_tokens), 0),
			COALESCE(sum(cost_usd), 0)
		FROM run`).Scan(&e.RunTotal, &e.RunSuccess, &e.RunFailed, &e.Tokens, &e.CostUSD); err != nil {
		return e, err
	}
	if err := s.pool.QueryRow(ctx, `
		SELECT count(*), count(*) FILTER (WHERE status = '通过') FROM gate`).
		Scan(&e.GateTotal, &e.GatePassed); err != nil {
		return e, err
	}
	if err := s.pool.QueryRow(ctx, `
		SELECT count(*), count(*) FILTER (WHERE decided_by = 'system')
		FROM decision WHERE status = '已执行'`).
		Scan(&e.DecisionTotal, &e.DecisionAuto); err != nil {
		return e, err
	}
	if err := s.pool.QueryRow(ctx, `
		SELECT count(*) FILTER (WHERE status = '已完成'),
			count(*) FILTER (WHERE status = '已完成' AND plan_due IS NOT NULL AND actual_done <= plan_due)
		FROM task`).Scan(&e.TaskDone, &e.TaskOnTime); err != nil {
		return e, err
	}
	return e, nil
}
