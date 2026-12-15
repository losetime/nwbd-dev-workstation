// Command mock-approval 是本地测试用的钉钉审批模拟服务。
// 平台通过 NWBD_WS_APPROVAL_API_BASE 指向它，即可在不触发真实钉钉审批的情况下
// 跑通 04 项目策划审批、03 退回 02、重启任务等流程。
package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// draftPDF 是一份最小可用的合同初稿，供本地测试下载。
const draftPDF = `%PDF-1.1
1 0 obj
<< /Type /Catalog /Pages 2 0 R >>
endobj
2 0 obj
<< /Type /Pages /Kids [3 0 R] /Count 1 >>
endobj
3 0 obj
<< /Type /Page /Parent 2 0 R /MediaBox [0 0 300 144] /Contents 4 0 R /Resources << /Font << /F1 5 0 R >> >> >>
endobj
4 0 obj
<< /Length 55 >>
stream
BT /F1 18 Tf 20 100 Td (Contract Draft) Tj ET
endstream
endobj
5 0 obj
<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>
endobj
trailer
<< /Size 6 /Root 1 0 R >>
%%EOF
`

type formValue struct {
	ID            string `json:"id,omitempty"`
	Name          string `json:"name"`
	Value         string `json:"value"`
	ExtValue      string `json:"extValue,omitempty"`
	ComponentType string `json:"componentType,omitempty"`
}

type task struct {
	TaskID        int64  `json:"taskId"`
	UserID        string `json:"userId"`
	Status        string `json:"status"`
	Result        string `json:"result"`
	ActivityID    string `json:"activityId"`
	TaskGroupName string `json:"taskGroupName"`
	CreateTime    string `json:"createTime"`
	FinishTime    string `json:"finishTime,omitempty"`
}

type operation struct {
	UserID   string `json:"userId"`
	Date     string `json:"date"`
	Type     string `json:"type"`
	Result   string `json:"result"`
	Remark   string `json:"remark,omitempty"`
	ShowName string `json:"showName"`
}

type instance struct {
	ID           string
	Title        string
	Status       string
	Result       string
	BusinessID   string
	OriginatorID string
	CreateTime   time.Time
	FinishTime   *time.Time
	Form         []formValue
	Tasks        []task
	Operations   []operation
	Node         int // 当前节点下标；len(nodes) 表示完成
	Nodes        []nodeDef
	NextTaskID   int64
	ProcessCode  string
}

type nodeDef struct {
	Activity string
	Name     string
	User     string // originator / pm
	Short    string
}

var planningNodes = []nodeDef{
	{"c5e6_d947", "01 \u9879\u76ee\u53d1\u8d77\u5e76\u786e\u5b9a\u4eba\u5458\uff08\u7814\u53d1\u90e8\u7ecf\u7406\uff09", "originator", "发起"},
	{"4954_b5cf", "02 \u9879\u76ee\u7b56\u5212\uff08\u9879\u76ee\u7ecf\u7406\uff09", "pm", "项目策划"},
	{"a3db_0d51", "03 \u9879\u76ee\u7b56\u5212\u8bc4\u5ba1\uff08\u56db\u4eba\u4f1a\u7b7e\uff1b\u4e0d\u901a\u8fc7\u8bf7\u9000\u56de\u300c02 \u9879\u76ee\u7b56\u5212\uff08\u9879\u76ee\u7ecf\u7406\uff09\u300d\uff0c\u52ff\u70b9\u62d2\u7edd\uff09", "originator", "评审"},
	{"2a24_292a", "04 \u51b3\u5b9a\u81ea\u7814\u6216\u5916\u534f\uff08\u7814\u53d1\u90e8\u7ecf\u7406\uff09", "originator", "决策"},
	{"8ed0_871f", "05 \u7b56\u5212\u5f52\u6863\uff08\u9879\u76ee\u7ecf\u7406\uff09", "pm", "归档"},
}

var procurementNodes = []nodeDef{
	{"c5e6_d947", "01 \u91c7\u8d2d\u7533\u8bf7\uff08\u9879\u76ee\u8d1f\u8d23\u4eba\uff09", "originator", "采购申请"},
	{"4954_b5cf", "02 \u9879\u76ee\u7ecf\u7406\u5ba1\u6279\uff08\u9879\u76ee\u7ecf\u7406\uff09", "pm", "项目经理"},
	{"a3db_0d51", "03 \u91c7\u8d2d\u90e8\u5ba1\u6279\uff08\u91c7\u8d2d\u90e8\uff09", "originator", "采购部"},
	{"2a24_292a", "04 \u8d22\u52a1/\u9884\u7b97\u5ba1\u6279\uff08\u8d22\u52a1\uff09", "originator", "财务"},
	{"8ed0_871f", "05 \u91c7\u8d2d\u5f52\u6863\uff08\u9879\u76ee\u7ecf\u7406\uff09", "pm", "归档"},
}

var contractNodes = []nodeDef{
	{"contract_01", "\u5408\u540c\u5ba1\u6279", "originator", "合同"},
}

func flowNodes(processCode string) []nodeDef {
	switch strings.TrimSpace(processCode) {
	case env("MOCK_PROCUREMENT_PROCESS_CODE", "PROC-RIYJB6OV-4J3MFJJ8O47C42WY07Q82-DMYF8F4J-2"):
		return procurementNodes
	case env("MOCK_CONTRACT_PROCESS_CODE", "PROC-ACB82876-19CB-4B99-8FF1-8CAB8EB0223F"):
		return contractNodes
	default:
		return planningNodes
	}
}

func instNodes(inst *instance) []nodeDef {
	if len(inst.Nodes) == 0 {
		inst.Nodes = flowNodes(inst.ProcessCode)
	}
	return inst.Nodes
}

type server struct {
	mu        sync.Mutex
	instances map[string]*instance
	contract  string
	stateFile string
}

func newServer() *server {
	s := &server{
		instances: map[string]*instance{},
		contract:  env("MOCK_CONTRACT_INSTANCE", "okeiHcI-RTukhrsTmLcIpw05041796116798"),
		stateFile: strings.TrimSpace(os.Getenv("MOCK_STATE_FILE")),
	}
	s.loadState()
	return s
}

// loadState ????????????????????????
func (s *server) loadState() {
	if s.stateFile == "" {
		return
	}
	raw, err := os.ReadFile(s.stateFile)
	if err != nil {
		return
	}
	var saved struct {
		Instances map[string]*instance `json:"instances"`
	}
	if err := json.Unmarshal(raw, &saved); err != nil {
		log.Printf("?? mock ???????%v", err)
		return
	}
	if saved.Instances == nil {
		return
	}
	for id, inst := range saved.Instances {
		if inst == nil {
			continue
		}
		if len(inst.Nodes) == 0 {
			inst.Nodes = flowNodes(inst.ProcessCode)
		}
		s.instances[id] = inst
	}
	log.Printf("??? %d ? mock ????", len(s.instances))
}

// persistLocked ??? s.mu ????
func (s *server) persistLocked() {
	if s.stateFile == "" {
		return
	}
	if err := os.MkdirAll(filepath.Dir(s.stateFile), 0o755); err != nil {
		log.Printf("?? mock ???????%v", err)
		return
	}
	raw, err := json.MarshalIndent(map[string]any{"instances": s.instances}, "", "  ")
	if err != nil {
		log.Printf("??? mock ?????%v", err)
		return
	}
	if err := os.WriteFile(s.stateFile, raw, 0o644); err != nil {
		log.Printf("?? mock ?????%v", err)
	}
}

func env(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}

func cstNow() string {
	return time.Now().In(time.FixedZone("CST", 8*3600)).Format("2006-01-02T15:04:05Z")
}

func (s *server) nextTaskID() int64 {
	return time.Now().UnixNano() / 1000
}

func (s *server) pmUser(inst *instance) string {
	for _, f := range inst.Form {
		if !strings.Contains(f.Name, "项目经理") {
			continue
		}
		var ids []string
		if json.Unmarshal([]byte(f.Value), &ids) == nil && len(ids) > 0 {
			return ids[0]
		}
		if f.ExtValue != "" {
			var items []struct {
				EmplID string `json:"emplId"`
			}
			if json.Unmarshal([]byte(f.ExtValue), &items) == nil && len(items) > 0 {
				return items[0].EmplID
			}
		}
	}
	return inst.OriginatorID
}

func (s *server) userFor(inst *instance, kind string) string {
	if kind == "pm" {
		return s.pmUser(inst)
	}
	return inst.OriginatorID
}

func (s *server) addTask(inst *instance, node int) {
	def := instNodes(inst)[node]
	inst.Tasks = append(inst.Tasks, task{
		TaskID: s.nextTaskID(), UserID: s.userFor(inst, def.User),
		Status: "RUNNING", Result: "NONE", ActivityID: def.Activity,
		TaskGroupName: def.Name, CreateTime: cstNow(),
	})
}

func (s *server) runningTask(inst *instance) *task {
	for i := range inst.Tasks {
		if inst.Tasks[i].Status == "RUNNING" {
			return &inst.Tasks[i]
		}
	}
	return nil
}

func (s *server) advance(inst *instance, actioner, result string) bool {
	t := s.runningTask(inst)
	if t == nil {
		return false
	}
	t.Status = "COMPLETED"
	t.Result = strings.ToUpper(result)
	t.FinishTime = cstNow()
	inst.Operations = append(inst.Operations, operation{
		UserID: actioner, Date: cstNow(), Type: "EXECUTE_TASK_NORMAL",
		Result: strings.ToUpper(result), ShowName: t.TaskGroupName,
	})
	if result == "refuse" {
		inst.Status = "COMPLETED"
		inst.Result = "refuse"
		now := time.Now()
		inst.FinishTime = &now
		inst.Node = len(instNodes(inst))
		return true
	}
	inst.Node++
	if inst.Node >= len(instNodes(inst)) {
		inst.Status = "COMPLETED"
		inst.Result = "agree"
		now := time.Now()
		inst.FinishTime = &now
		return true
	}
	s.addTask(inst, inst.Node)
	return true
}

func (s *server) handleToken(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, map[string]any{"accessToken": "mock-token", "expireIn": 7200})
}

func (s *server) handleInstances(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch r.Method {
	case http.MethodPost:
		var req struct {
			ProcessCode         string      `json:"processCode"`
			OriginatorUserID    string      `json:"originatorUserId"`
			FormComponentValues []formValue `json:"formComponentValues"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		id := fmt.Sprintf("MOCK-04-%d", time.Now().UnixNano())
		title := "mock提交的04_项目策划流程"
		if req.ProcessCode == env("MOCK_PROCUREMENT_PROCESS_CODE", "PROC-RIYJB6OV-4J3MFJJ8O47C42WY07Q82-DMYF8F4J-2") {
			title = "mock提交的采购审批"
		}
		inst := &instance{
			ID: id, Title: title, Status: "RUNNING",
			BusinessID:   "MOCK-BIZ-" + strconv.FormatInt(time.Now().Unix(), 10),
			OriginatorID: req.OriginatorUserID, CreateTime: time.Now(),
			Form: req.FormComponentValues, Node: 0, ProcessCode: req.ProcessCode,
			Nodes:      flowNodes(req.ProcessCode),
			Operations: []operation{{UserID: req.OriginatorUserID, Date: cstNow(), Type: "START_PROCESS_INSTANCE", Result: "NONE", ShowName: "提交申请"}},
		}
		s.addTask(inst, 0)
		s.instances[id] = inst
		s.persistLocked()
		writeJSON(w, map[string]any{"instanceId": id})
	case http.MethodGet:
		id := r.URL.Query().Get("processInstanceId")
		inst := s.instances[id]
		if inst == nil {
			http.Error(w, "instance not found", http.StatusNotFound)
			return
		}
		writeJSON(w, s.detail(inst))
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *server) handleExecute(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var req struct {
		ProcessInstanceID string `json:"processInstanceId"`
		TaskID            int64  `json:"taskId"`
		Result            string `json:"result"`
		ActionerUserID    string `json:"actionerUserId"`
		Remark            string `json:"remark"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	inst := s.instances[req.ProcessInstanceID]
	if inst == nil || inst.Status != "RUNNING" {
		writeJSON(w, map[string]any{"code": "aflowProcessInstCanNotBeExecuted", "message": "审批状态异常，无法执行"})
		return
	}
	t := s.runningTask(inst)
	if t == nil || t.TaskID != req.TaskID {
		writeJSON(w, map[string]any{"code": "aflowProcessInstCanNotBeExecuted", "message": "审批状态异常，无法执行"})
		return
	}
	if req.Remark != "" {
		inst.Operations = append(inst.Operations, operation{
			UserID: req.ActionerUserID, Date: cstNow(), Type: "ADD_REMARK",
			Result: "NONE", Remark: req.Remark, ShowName: t.TaskGroupName,
		})
	}
	s.advance(inst, req.ActionerUserID, req.Result)
	s.persistLocked()
	writeJSON(w, map[string]any{"result": true, "success": true})
}

func (s *server) handleTerminate(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var req struct {
		ProcessInstanceID string `json:"processInstanceId"`
		Remark            string `json:"remark"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	if inst := s.instances[req.ProcessInstanceID]; inst != nil {
		inst.Status = "TERMINATED"
		inst.Result = "agree"
		now := time.Now()
		inst.FinishTime = &now
		inst.Operations = append(inst.Operations, operation{
			UserID: "system", Date: cstNow(), Type: "TERMINATE_PROCESS_INSTANCE",
			Result: "NONE", Remark: req.Remark, ShowName: "撤销审批",
		})
		s.persistLocked()
	}
	writeJSON(w, map[string]any{"result": true, "success": true})
}

func (s *server) handleInstanceIDs(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ProcessCode string `json:"processCode"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	s.mu.Lock()
	defer s.mu.Unlock()
	ids := make([]string, 0, len(s.instances))
	for id, inst := range s.instances {
		if req.ProcessCode != "" && inst.ProcessCode != "" && inst.ProcessCode != req.ProcessCode {
			continue
		}
		ids = append(ids, id)
	}
	writeJSON(w, map[string]any{"result": map[string]any{"list": ids}})
}

func (s *server) detail(inst *instance) map[string]any {
	tasks := make([]task, len(inst.Tasks))
	copy(tasks, inst.Tasks)
	ops := make([]operation, len(inst.Operations))
	copy(ops, inst.Operations)
	forms := make([]formValue, len(inst.Form))
	copy(forms, inst.Form)
	out := map[string]any{
		"instanceId": inst.ID, "title": inst.Title, "status": inst.Status,
		"result": inst.Result, "businessId": inst.BusinessID,
		"originatorUserId":    inst.OriginatorID,
		"createTime":          inst.CreateTime.In(time.FixedZone("CST", 8*3600)).Format("2006-01-02T15:04:05Z"),
		"formComponentValues": forms, "tasks": tasks, "operationRecords": ops,
	}
	if inst.FinishTime != nil {
		out["finishTime"] = inst.FinishTime.In(time.FixedZone("CST", 8*3600)).Format("2006-01-02T15:04:05Z")
	}
	return out
}

func (s *server) currentNode(inst *instance) string {
	nodes := instNodes(inst)
	if inst.Node >= 0 && inst.Node < len(nodes) {
		return nodes[inst.Node].Name
	}
	return ""
}

func (s *server) seedContract(w http.ResponseWriter, r *http.Request) {
	var req struct {
		InstanceID   string `json:"instance_id"`
		ProjectCode  string `json:"project_code"`
		ContractName string `json:"contract_name"`
		Customer     string `json:"customer"`
		Amount       string `json:"amount"`
		PMID         string `json:"pm_id"`
		PMName       string `json:"pm_name"`
		DraftURL     string `json:"draft_url"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	pick := func(value, envKey, def string) string {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
		return env(envKey, def)
	}
	projectCode := pick(req.ProjectCode, "MOCK_PROJECT_CODE", "26HT112")
	contractName := pick(req.ContractName, "MOCK_CONTRACT_NAME", "课程考核管理系统")
	customer := pick(req.Customer, "MOCK_CUSTOMER", "陆军工程大学")
	amount := pick(req.Amount, "MOCK_CONTRACT_AMOUNT", "996000")
	pmID := pick(req.PMID, "MOCK_PM_ID", "17361269875072498")
	pmName := pick(req.PMName, "MOCK_PM_NAME", "朱凯亮")
	// 默认留空：由 runner 从项目「售前与合同签订」目录里自动挑初稿。
	// 需要固定文件时再在请求或 MOCK_CONTRACT_DRAFT_URL 里填地址。
	draft := pick(req.DraftURL, "MOCK_CONTRACT_DRAFT_URL", "")

	s.mu.Lock()
	instID := strings.TrimSpace(req.InstanceID)
	if instID == "" {
		instID = fmt.Sprintf("DEMO-CONTRACT-%d", time.Now().UnixNano())
	}
	now := time.Now()
	inst := &instance{
		ID: instID, Title: "刘玉婷提交的03_销售合同签订", Status: "COMPLETED", Result: "agree",
		BusinessID: fmt.Sprintf("DEMO-BIZ-%d", time.Now().UnixNano()), OriginatorID: "17125394869227702", CreateTime: now,
		FinishTime: &now, Node: len(contractNodes),
		ProcessCode: env("MOCK_CONTRACT_PROCESS_CODE", "PROC-ACB82876-19CB-4B99-8FF1-8CAB8EB0223F"),
		Nodes:       contractNodes,
		Form: []formValue{
			{Name: "项目代号", Value: projectCode},
			{Name: "合同名称", Value: contractName},
			{Name: "甲方单位", Value: customer},
			{Name: "合同金额（元）", Value: amount},
			{Name: "项目经理（项目部经理指派）", Value: pmName,
				ExtValue: fmt.Sprintf(`[{"emplId":"%s","name":"%s"}]`, pmID, pmName)},
			{Name: "合同初稿文件存放位置", Value: draft},
		},
		Operations: []operation{
			{UserID: "17125394869227702", Date: cstNow(), Type: "START_PROCESS_INSTANCE", Result: "NONE", ShowName: "提交申请"},
			{UserID: "016521436326414312", Date: cstNow(), Type: "EXECUTE_TASK_NORMAL", Result: "AGREE", ShowName: "01 项目部经理指派项目经理（杨盼盼）"},
		},
	}
	s.instances[inst.ID] = inst
	s.persistLocked()
	s.mu.Unlock()

	synced, syncErr := syncProject(inst.ID)
	writeJSON(w, map[string]any{
		"ok": true, "instance_id": inst.ID,
		"project_synced": synced, "sync_error": syncErr,
	})
}

// syncProject 通知平台把这条实例补建成项目（本地开发链路）。
func syncProject(instanceID string) (bool, string) {
	return postDev("DEV_SYNC_URL", map[string]string{"instance_id": instanceID})
}

// clearProjects 通知平台清空项目数据与 Nextcloud 目录。
func clearProjects() (bool, string) {
	return postDev("DEV_CLEAR_URL", map[string]string{})
}

func postDev(envKey string, payload any) (bool, string) {
	target := strings.TrimSpace(env(envKey, ""))
	if target == "" {
		return false, "未配置 " + envKey
	}
	body, _ := json.Marshal(payload)
	req, err := http.NewRequest(http.MethodPost, target, bytes.NewReader(body))
	if err != nil {
		return false, err.Error()
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Dev-Token", env("DEV_SYNC_TOKEN", ""))

	client := &http.Client{Timeout: 30 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return false, err.Error()
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 300 {
		return false, strings.TrimSpace(string(raw))
	}
	return true, ""
}

// reset 清空全部实例，方便重新开始测试。
func (s *server) reset(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.instances = map[string]*instance{}
	s.persistLocked()
	writeJSON(w, map[string]any{"ok": true})
}

// clearAll 清空 mock 实例，并通知平台删除项目与 Nextcloud 目录。
func (s *server) clearAll(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.instances = map[string]*instance{}
	s.persistLocked()
	s.mu.Unlock()

	ok, message := clearProjects()
	writeJSON(w, map[string]any{"ok": ok, "message": message})
}

// clearInstance 清空单个审批实例及其表单「项目编号」对应的平台项目，不影响其他项目。
func (s *server) clearInstance(w http.ResponseWriter, r *http.Request) {
	var req struct {
		InstanceID string `json:"instance_id"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)

	s.mu.Lock()
	inst := s.instances[req.InstanceID]
	if inst == nil {
		s.mu.Unlock()
		writeJSON(w, map[string]any{"ok": false, "message": "审批实例不存在"})
		return
	}
	projectCode := ""
	for _, f := range inst.Form {
		// 种子实例的字段是「项目代号」，审批流表单可能是「项目编号」，两个都认。
		if f.Name == "项目代号" || f.Name == "项目编号" {
			projectCode = strings.TrimSpace(f.Value)
			if projectCode != "" {
				break
			}
		}
	}
	delete(s.instances, req.InstanceID)
	s.persistLocked()
	s.mu.Unlock()

	// 无论表单有没有项目编号都尝试平台清理：优先按编号，平台侧会按实例号回查。
	ok, message := postDev("DEV_CLEAR_PROJECT_URL", map[string]string{
		"project_code": projectCode, "instance_id": req.InstanceID,
	})
	log.Printf("clear-instance %s project_code=%q platform_ok=%v %s", req.InstanceID, projectCode, ok, message)
	writeJSON(w, map[string]any{"ok": ok, "project_code": projectCode, "instance_id": req.InstanceID, "message": message})
}

// draftFile 返回一份可下载的合同初稿，替代原来的文件管理页面链接。
func (s *server) draftFile(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", `attachment; filename="contract-draft.pdf"`)
	_, _ = w.Write([]byte(draftPDF))
}

func (s *server) controlList(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ids := make([]string, 0, len(s.instances))
	for id := range s.instances {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	out := make([]map[string]any, 0, len(ids))
	for _, id := range ids {
		inst := s.instances[id]
		nodeViews := make([]map[string]string, 0, len(instNodes(inst)))
		for _, n := range instNodes(inst) {
			key := n.Short
			if key == "" {
				key = n.Name
			}
			runes := []rune(n.Name)
			nodeKey := ""
			if len(runes) >= 2 {
				nodeKey = string(runes[:2])
			}
			nodeViews = append(nodeViews, map[string]string{"k": nodeKey, "label": key})
		}
		out = append(out, map[string]any{
			"id": inst.ID, "title": inst.Title, "status": inst.Status, "result": inst.Result,
			"node": s.currentNode(inst), "node_index": inst.Node, "nodes": nodeViews,
			"create_time": inst.CreateTime.In(time.FixedZone("CST", 8*3600)).Format("2006-01-02T15:04:05Z"),
			"form":        inst.Form, "tasks": inst.Tasks, "operations": inst.Operations,
		})
	}
	writeJSON(w, map[string]any{"instances": out})
}

func (s *server) controlAction(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/mock/instances/")
	parts := strings.Split(path, "/")
	if len(parts) < 2 {
		http.NotFound(w, r)
		return
	}
	id, action := parts[0], parts[1]
	s.mu.Lock()
	defer s.mu.Unlock()
	inst := s.instances[id]
	if inst == nil {
		http.NotFound(w, r)
		return
	}
	switch action {
	case "advance":
		t := s.runningTask(inst)
		if t == nil {
			http.Error(w, "no running task", http.StatusConflict)
			return
		}
		s.advance(inst, t.UserID, "agree")
	case "return":
		if inst.Status != "RUNNING" || inst.Node != 2 {
			http.Error(w, "只有 03 评审节点可以退回 02", http.StatusConflict)
			return
		}
		t := s.runningTask(inst)
		if t != nil {
			t.Status = "CANCELED"
			t.FinishTime = cstNow()
		}
		inst.Node = 1
		inst.Operations = append(inst.Operations, operation{
			UserID: t.UserID, Date: cstNow(), Type: "REDIRECT_PROCESS",
			Result: "NONE", ShowName: "03 退回 02", Remark: "退回项目经理修改",
		})
		s.addTask(inst, 1)
	case "reject":
		t := s.runningTask(inst)
		if t == nil {
			http.Error(w, "no running task", http.StatusConflict)
			return
		}
		s.advance(inst, t.UserID, "refuse")
	case "terminate":
		inst.Status = "TERMINATED"
		inst.Result = "agree"
		now := time.Now()
		inst.FinishTime = &now
	case "delete":
		delete(s.instances, id)
	case "form":
		var body struct {
			Name  string `json:"name"`
			Value string `json:"value"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		found := false
		for i := range inst.Form {
			if inst.Form[i].Name == body.Name {
				inst.Form[i].Value = body.Value
				found = true
			}
		}
		if !found {
			inst.Form = append(inst.Form, formValue{Name: body.Name, Value: body.Value})
		}
	default:
		http.NotFound(w, r)
		return
	}
	s.persistLocked()
	writeJSON(w, map[string]any{"ok": true})
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(v)
}

func (s *server) ui(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write([]byte(uiHTML2))
}

func main() {
	s := newServer()
	mux := http.NewServeMux()
	mux.HandleFunc("/v1.0/oauth2/accessToken", s.handleToken)
	mux.HandleFunc("/v1.0/workflow/processInstances/execute", s.handleExecute)
	mux.HandleFunc("/v1.0/workflow/processInstances/terminate", s.handleTerminate)
	mux.HandleFunc("/v1.0/workflow/processes/instanceIds/query", s.handleInstanceIDs)
	mux.HandleFunc("/v1.0/workflow/processInstances", s.handleInstances)
	mux.HandleFunc("/mock/seed-contract", s.seedContract)
	mux.HandleFunc("/mock/reset", s.reset)
	mux.HandleFunc("/mock/clear-all", s.clearAll)
	mux.HandleFunc("/mock/clear-instance", s.clearInstance)
	mux.HandleFunc("/mock/draft.pdf", s.draftFile)
	mux.HandleFunc("/mock/instances/", s.controlAction)
	mux.HandleFunc("/mock/instances", s.controlList)
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{"ok": true, "instances": len(s.instances)})
	})
	mux.HandleFunc("/", s.ui)
	addr := env("MOCK_ADDR", ":8788")
	log.Printf("审批模拟服务已启动 %s", addr)
	log.Fatal(http.ListenAndServe(addr, mux))
}
