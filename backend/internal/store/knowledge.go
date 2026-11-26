package store

import (
	"context"
	"encoding/json"
	"math"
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
	Score      float64
	UpdatedAt  time.Time
}

// KnowledgeRef 是交给模型的资料引用（[K1]、[K2]…），生成时随产出一起落库，
// 复核时按同一编号核对，避免重新检索导致编号错位。
type KnowledgeRef struct {
	Ref        string `json:"ref"`
	DocID      string `json:"doc_id"`
	Title      string `json:"title"`
	SourceType string `json:"source_type"`
	Content    string `json:"content"`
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

// SearchKnowledge 按关键词在项目知识库里检索。
//
// 评分是 BM25 的轻量实现：词频、文档频率、长度归一化，再加标题命中、
// 查询覆盖率、整句命中和时间衰减。chunk 表按段存储，后续可平滑换成向量检索。
func (s *Store) SearchKnowledge(ctx context.Context, projectID, query string, limit int) ([]KnowledgeHit, error) {
	if limit <= 0 || limit > 50 {
		limit = 8
	}
	rows, err := s.pool.Query(ctx, `
		SELECT c.id, c.doc_id, c.content, d.title, d.source_type, d.source_id, d.updated_at
		FROM knowledge_chunk c JOIN knowledge_doc d ON d.id = c.doc_id
		WHERE c.project_id = $1
		ORDER BY d.updated_at DESC LIMIT 5000`, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	type chunkRow struct {
		id, docID, content, title, sourceType, sourceID string
		updated                                         time.Time
	}
	chunks := make([]chunkRow, 0, 256)
	totalLen := 0
	for rows.Next() {
		var c chunkRow
		if err := rows.Scan(&c.id, &c.docID, &c.content, &c.title, &c.sourceType, &c.sourceID, &c.updated); err != nil {
			return nil, err
		}
		chunks = append(chunks, c)
		totalLen += len([]rune(c.content))
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(chunks) == 0 {
		return []KnowledgeHit{}, nil
	}

	terms := queryTerms(query)
	if len(terms) == 0 {
		hits := make([]KnowledgeHit, 0, limit)
		for _, c := range chunks {
			if len(hits) >= limit {
				break
			}
			hits = append(hits, KnowledgeHit{
				DocID: c.docID, Title: c.title, SourceType: c.sourceType, SourceID: c.sourceID,
				Content: truncateRunes(c.content, 700), Score: 0.5, UpdatedAt: c.updated,
			})
		}
		return hits, nil
	}

	// 文档频率：一个块内命中一次即算一次，标题命中同样计入。
	df := make(map[string]int, len(terms))
	for _, c := range chunks {
		text := strings.ToLower(c.content)
		title := strings.ToLower(c.title)
		for _, term := range terms {
			if strings.Contains(text, term) || strings.Contains(title, term) {
				df[term]++
			}
		}
	}

	const k1, b = 1.2, 0.75
	avgLen := float64(totalLen) / float64(len(chunks))
	total := float64(len(chunks))
	lowerQuery := strings.ToLower(strings.TrimSpace(query))

	type scored struct {
		hit   KnowledgeHit
		score float64
	}
	candidates := make([]scored, 0, 32)
	for _, c := range chunks {
		text := strings.ToLower(c.content)
		title := strings.ToLower(c.title)
		dl := float64(len([]rune(c.content)))
		score := 0.0
		matched := 0
		for _, term := range terms {
			tf := strings.Count(text, term)
			titleHit := strings.Contains(title, term)
			if tf == 0 && !titleHit {
				continue
			}
			idf := math.Log(1 + (total-float64(df[term])+0.5)/(float64(df[term])+0.5))
			if tf > 0 {
				score += idf * (float64(tf) * (k1 + 1)) / (float64(tf) + k1*(1-b+b*dl/avgLen))
			}
			if titleHit {
				score += idf * 2
			}
			matched++
		}
		if matched == 0 {
			continue
		}
		score += float64(matched) / float64(len(terms)) * 2
		if len([]rune(lowerQuery)) >= 2 && strings.Contains(text, lowerQuery) {
			score += 3
		}
		if days := time.Since(c.updated).Hours() / 24; days > 0 {
			score += 0.3 * math.Exp(-days/180)
		}
		candidates = append(candidates, scored{
			hit: KnowledgeHit{
				DocID: c.docID, Title: c.title, SourceType: c.sourceType, SourceID: c.sourceID,
				Content: truncateRunes(c.content, 700), UpdatedAt: c.updated,
			},
			score: score,
		})
	}

	sort.SliceStable(candidates, func(i, j int) bool {
		if candidates[i].score != candidates[j].score {
			return candidates[i].score > candidates[j].score
		}
		return candidates[i].hit.UpdatedAt.After(candidates[j].hit.UpdatedAt)
	})

	// 同一份资料最多取 2 段，让上下文覆盖更多来源。
	hits := make([]KnowledgeHit, 0, limit)
	perDoc := make(map[string]int, limit)
	for _, c := range candidates {
		if perDoc[c.hit.DocID] >= 2 {
			continue
		}
		perDoc[c.hit.DocID]++
		c.hit.Score = math.Round(c.score*100) / 100
		hits = append(hits, c.hit)
		if len(hits) >= limit {
			break
		}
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
	var evalTokens int64
	var evalCost float64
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
	// 评测消耗也计入模型用量，但不算进生产执行成功率。
	if err := s.pool.QueryRow(ctx, `
		SELECT COALESCE(sum(prompt_tokens + completion_tokens), 0), COALESCE(sum(cost_usd), 0)
		FROM eval_run`).Scan(&evalTokens, &evalCost); err != nil {
		return e, err
	}
	e.Tokens += evalTokens
	e.CostUSD += evalCost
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
