package assistprep

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"path"
	"path/filepath"
	"strings"
	"time"

	"nwbd-dev-workstation/internal/filedir"
	"nwbd-dev-workstation/internal/nextcloud"
	"nwbd-dev-workstation/internal/store"
)

const (
	assistSkillProcurementReview = "hardware-procurement-review"
	assistSourcePriceCompare     = "procurement_price_compare"

	assistResultMaxBytes   = 20 << 20
	assistContractMaxBytes = 50 << 20
	assistPlanMaxBytes     = 50 << 20
)

type File struct {
	Name        string
	ContentType string
	Content     []byte
}

// Preparer 负责把采购比价入站事件准备成 TT34 智能核对辅助任务。
// 由 worker 中的持久化作业循环调用，重启不丢。
type Preparer struct {
	store *store.Store
	dav   *nextcloud.Client
	log   *slog.Logger
}

// New 构造辅助任务准备器。
func New(st *store.Store, dav *nextcloud.Client, log *slog.Logger) *Preparer {
	if log == nil {
		log = slog.Default()
	}
	return &Preparer{store: st, dav: dav, log: log}
}

// isLatestProcurementEvent 判断该事件是否仍是任务下最新一次比价入站，
// 防止先开始、后结束的旧事件覆盖新事件准备的辅助任务。
func (p *Preparer) isLatestProcurementEvent(ctx context.Context, taskID, eventID string) bool {
	latest, err := p.store.LatestProcurementEventID(ctx, taskID)
	if err != nil {
		p.log.Warn("读取最新采购比价事件失败，按当前事件继续", "task", taskID, "error", err)
		return true
	}
	return latest == "" || latest == eventID
}

// Prepare 下载采购结果表、合同技术要求和项目策划任务书，
// 按 task_id + kind 覆盖写入一条待执行辅助任务；任何资料缺失都落一条失败记录。
// 只有在数据库写入失败等可重试场景才返回错误。
func (p *Preparer) Prepare(
	ctx context.Context, project *store.Project, task *store.BoardTask, eventID, fileURL string,
) error {
	if project == nil || task == nil {
		return fmt.Errorf("项目或任务不存在")
	}
	base := store.TaskAssistInput{
		TaskID:        task.ID,
		Kind:          store.TaskAssistKindProcurementReview,
		SkillName:     assistSkillProcurementReview,
		SourceType:    assistSourcePriceCompare,
		SourceEventID: eventID,
		Status:        store.TaskAssistPending,
	}

	fail := func(err error) error {
		if !p.isLatestProcurementEvent(ctx, task.ID, eventID) {
			p.log.Info("采购比价已有更新事件，丢弃旧的智能核对准备结果", "task", task.ID, "event", eventID)
			return nil
		}
		base.Status = store.TaskAssistFailed
		base.Error = err.Error()
		summary, _ := json.Marshal(map[string]any{"status": store.TaskAssistFailed})
		base.Summary = summary
		if _, upsertErr := p.store.UpsertTaskAssist(ctx, base); upsertErr != nil {
			p.log.Warn("写入采购智能核对失败记录失败", "task", task.ID, "error", upsertErr)
			return upsertErr
		}
		return nil
	}

	result, err := downloadAssistHTTPFile(ctx, fileURL, assistResultMaxBytes)
	if err != nil {
		return fail(fmt.Errorf("下载采购结果表失败：%w", err))
	}
	if filepath.Ext(result.Name) == "" && looksLikeZip(result.Content) {
		result.Name += ".xlsx"
	}
	if !strings.EqualFold(filepath.Ext(result.Name), ".xlsx") {
		return fail(fmt.Errorf("采购结果表不是 xlsx（文件名：%s）", result.Name))
	}
	if !looksLikeZip(result.Content) {
		return fail(fmt.Errorf("采购结果表内容不是有效的 xlsx"))
	}
	base.InputResultName = result.Name
	base.InputResult = result.Content

	contract, err := p.loadAssistContract(ctx, project)
	if err != nil {
		return fail(fmt.Errorf("获取合同技术要求失败：%w", err))
	}
	base.InputContractName = contract.Name
	base.InputContract = contract.Content

	plan, err := p.loadAssistPlan(ctx, project)
	if err != nil {
		return fail(fmt.Errorf("获取项目策划任务书失败：%w", err))
	}
	base.InputPlanName = plan.Name
	base.InputPlan = plan.Content

	if !p.isLatestProcurementEvent(ctx, task.ID, eventID) {
		p.log.Info("采购比价已有更新事件，丢弃旧的智能核对准备结果", "task", task.ID, "event", eventID)
		return nil
	}
	if _, err := p.store.UpsertTaskAssist(ctx, base); err != nil {
		p.log.Warn("保存采购智能核对任务失败", "task", task.ID, "error", err)
		return err
	}
	p.log.Info("采购智能核对任务已就绪", "task", task.ID, "event", eventID,
		"result", result.Name, "contract", contract.Name, "plan", plan.Name)
	return nil
}

// LoadContract 取合同技术要求（供接口下载合同文件复用）。
func (p *Preparer) LoadContract(ctx context.Context, project *store.Project) (*File, error) {
	return p.loadAssistContract(ctx, project)
}

// loadAssistContract 取合同技术要求：优先项目合同初稿直链，其次 Nextcloud 项目目录。
func (p *Preparer) loadAssistContract(ctx context.Context, project *store.Project) (*File, error) {
	rawURL := strings.TrimSpace(project.ContractDraftURL)
	if rawURL != "" && isHTTPURL(rawURL) {
		file, err := downloadAssistHTTPFile(ctx, rawURL, assistContractMaxBytes)
		if err == nil {
			file.Name = inferContractName(file.Name, file.Content)
			if !isContractExt(file.Name) {
				return nil, fmt.Errorf("合同初稿不是 docx/pdf（文件名：%s）", file.Name)
			}
			return file, nil
		}
		// 直链失效时继续从项目目录里找。
	}

	if p.dav == nil || !p.dav.Enabled() {
		return nil, fmt.Errorf("平台未配置 Nextcloud 服务账号，也没有可下载的合同初稿直链")
	}
	dir, err := p.assistProjectDir(ctx, project)
	if err != nil {
		return nil, err
	}

	// 先找项目根目录，再找与合同相关的一级目录（例如「售前与合同签订」）。
	segsList := [][]string{{dir}}
	folders, _ := p.dav.List(ctx, dir)
	seen := map[string]bool{}
	for _, folder := range folders {
		if !folder.IsDir {
			continue
		}
		if !strings.Contains(folder.Name, "合同") && !strings.Contains(folder.Name, "商务") &&
			!strings.Contains(folder.Name, "售前") {
			continue
		}
		if seen[folder.Name] {
			continue
		}
		seen[folder.Name] = true
		segsList = append(segsList, []string{dir, folder.Name})
	}

	var best *nextcloud.FileInfo
	var bestSegs []string
	bestScore := -1
	for _, segs := range segsList {
		infos, err := p.dav.List(ctx, segs...)
		if err != nil {
			continue
		}
		for i := range infos {
			info := &infos[i]
			if info.IsDir || !isContractExt(info.Name) {
				continue
			}
			score := contractNameScore(info.Name)
			if best == nil || score > bestScore ||
				(score == bestScore && info.Modified.After(best.Modified)) {
				best = info
				bestScore = score
				bestSegs = append(append([]string{}, segs...), info.Name)
			}
		}
	}
	if best == nil {
		return nil, fmt.Errorf("项目目录「%s」中没有可用的合同技术要求（docx/pdf）", dir)
	}
	return p.readAssistDAVFile(ctx, best.Name, bestSegs, assistContractMaxBytes)
}

// loadAssistPlan 取项目策划任务书；数据库 content 为空时从 Nextcloud 归档路径回读。
func (p *Preparer) loadAssistPlan(ctx context.Context, project *store.Project) (*File, error) {
	plan, err := p.store.GetProjectPlanFile(ctx, project.ID)
	if err != nil {
		return nil, err
	}
	if plan == nil {
		return nil, fmt.Errorf("项目还没有上传项目策划任务书")
	}
	name := strings.TrimSpace(plan.FileName)
	if name == "" {
		name = "项目策划任务书.docx"
	}
	if len(plan.Content) > 0 {
		name = inferContractName(name, plan.Content)
		if !isPlanExt(name) {
			return nil, fmt.Errorf("项目策划任务书不是 docx/pdf（文件名：%s）", name)
		}
		return &File{Name: name, ContentType: plan.ContentType, Content: plan.Content}, nil
	}
	filePath := strings.Trim(strings.TrimSpace(plan.FilePath), "/")
	if filePath == "" {
		return nil, fmt.Errorf("项目策划任务书内容为空")
	}
	segs := strings.Split(filePath, "/")
	file, err := p.readAssistDAVFile(ctx, name, segs, assistPlanMaxBytes)
	if err != nil {
		return nil, err
	}
	file.Name = inferContractName(file.Name, file.Content)
	if !isPlanExt(file.Name) {
		return nil, fmt.Errorf("项目策划任务书不是 docx/pdf（文件名：%s）", file.Name)
	}
	return file, nil
}

func (p *Preparer) assistProjectDir(ctx context.Context, project *store.Project) (string, error) {
	if fd, err := p.store.FileDir(ctx, project.ID); err == nil && fd != nil && strings.TrimSpace(fd.DirName) != "" {
		return fd.DirName, nil
	}
	dir, _ := filedir.BuildDirectoryName(project.Code, project.Name)
	if strings.TrimSpace(dir) == "" {
		return "", fmt.Errorf("项目文件目录尚未就绪")
	}
	return dir, nil
}

func (p *Preparer) readAssistDAVFile(
	ctx context.Context, name string, segs []string, limit int64,
) (*File, error) {
	if p.dav == nil || !p.dav.Enabled() {
		return nil, fmt.Errorf("平台未配置 Nextcloud 服务账号")
	}
	body, contentType, _, err := p.dav.Get(ctx, segs...)
	if err != nil {
		return nil, fmt.Errorf("下载 Nextcloud 文件失败：%w", err)
	}
	defer body.Close()
	data, err := io.ReadAll(io.LimitReader(body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("文件超过 %d MB", limit>>20)
	}
	if len(data) == 0 {
		return nil, fmt.Errorf("文件内容为空")
	}
	if strings.TrimSpace(contentType) == "" {
		contentType = mime.TypeByExtension(strings.ToLower(filepath.Ext(name)))
	}
	return &File{Name: name, ContentType: contentType, Content: data}, nil
}

// downloadAssistHTTPFile 下载 http/https 文件；超时 30 秒，限制大小，拒绝网页。
func downloadAssistHTTPFile(ctx context.Context, rawURL string, limit int64) (*File, error) {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return nil, fmt.Errorf("地址不是有效的 http/https 链接")
	}
	if limit <= 0 {
		limit = assistResultMaxBytes
	}
	reqCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, parsed.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "nwbd-dev-workstation/1.0")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("文件超过 %d MB", limit>>20)
	}
	if len(data) == 0 {
		return nil, fmt.Errorf("下载内容为空")
	}
	contentType := resp.Header.Get("Content-Type")
	if strings.Contains(strings.ToLower(contentType), "text/html") || looksLikeHTML(data) {
		return nil, fmt.Errorf("返回的是网页而不是文件")
	}
	name := assistDownloadName(resp, parsed)
	return &File{Name: name, ContentType: contentType, Content: data}, nil
}

func assistDownloadName(resp *http.Response, parsed *url.URL) string {
	name := ""
	if cd := resp.Header.Get("Content-Disposition"); cd != "" {
		name = assistCDName(cd)
	}
	if name == "" {
		name = path.Base(parsed.Path)
	}
	name = strings.TrimSpace(strings.ReplaceAll(name, "\\", "-"))
	if name == "" || name == "." || name == "/" {
		name = "采购清单结果表"
	}
	if filepath.Ext(name) == "" {
		switch ct := strings.ToLower(resp.Header.Get("Content-Type")); {
		case strings.Contains(ct, "spreadsheet"), strings.Contains(ct, "xlsx"):
			name += ".xlsx"
		case strings.Contains(ct, "pdf"):
			name += ".pdf"
		case strings.Contains(ct, "word"), strings.Contains(ct, "docx"):
			name += ".docx"
		}
	}
	return filepath.Base(name)
}

func assistCDName(header string) string {
	for _, part := range strings.Split(header, ";") {
		part = strings.TrimSpace(part)
		if strings.HasPrefix(strings.ToLower(part), "filename*=") {
			value := part[len("filename*="):]
			if i := strings.Index(value, "''"); i >= 0 {
				value = value[i+2:]
			}
			if decoded, err := url.QueryUnescape(value); err == nil && decoded != "" {
				return decoded
			}
		}
	}
	for _, part := range strings.Split(header, ";") {
		part = strings.TrimSpace(part)
		if strings.HasPrefix(strings.ToLower(part), "filename=") {
			if value := strings.Trim(part[len("filename="):], `"`); value != "" {
				return value
			}
		}
	}
	return ""
}

func looksLikeHTML(data []byte) bool {
	sample := data
	if len(sample) > 256 {
		sample = sample[:256]
	}
	head := strings.ToLower(strings.TrimSpace(string(sample)))
	return strings.HasPrefix(head, "<!doctype html") || strings.HasPrefix(head, "<html")
}

func looksLikeZip(data []byte) bool {
	return len(data) >= 4 && data[0] == 'P' && data[1] == 'K' && data[2] == 3 && data[3] == 4
}

func isHTTPURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return false
	}
	return u.Scheme == "http" || u.Scheme == "https"
}

// inferContractName 下载地址没有扩展名时，按文件头补 .pdf/.docx。
func inferContractName(name string, content []byte) string {
	if filepath.Ext(name) != "" {
		return name
	}
	if len(content) >= 4 && content[0] == '%' && content[1] == 'P' && content[2] == 'D' && content[3] == 'F' {
		return name + ".pdf"
	}
	if looksLikeZip(content) {
		return name + ".docx"
	}
	return name
}

func isContractExt(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".doc", ".docx", ".pdf":
		return true
	}
	return false
}

func isPlanExt(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".doc", ".docx", ".pdf":
		return true
	}
	return false
}

func contractNameScore(name string) int {
	score := 0
	switch {
	case strings.Contains(name, "技术"):
		score += 5
	case strings.Contains(name, "要求"):
		score += 4
	case strings.Contains(name, "合同"):
		score += 3
	}
	if strings.Contains(name, "协议") {
		score += 2
	}
	if strings.EqualFold(filepath.Ext(name), ".docx") {
		score++
	}
	return score
}
