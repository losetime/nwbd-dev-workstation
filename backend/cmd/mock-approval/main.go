// Command mock-approval 是本地测试用的钉钉审批模拟服务。
// 平台通过 NWBD_WS_APPROVAL_API_BASE 指向它，即可在不触发真实钉钉审批的情况下
// 跑通 04 项目策划审批、03 退回 02、重启任务等流程。
package main

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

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
	NextTaskID   int64
	ProcessCode  string
}

type nodeDef struct {
	Activity string
	Name     string
	User     string // originator / pm
}

var nodes = []nodeDef{
	{"c5e6_d947", "01 项目发起并确定人员（研发部经理）", "originator"},
	{"4954_b5cf", "02 项目策划（项目经理）", "pm"},
	{"a3db_0d51", "03 项目策划评审（四人会签；不通过请退回「02 项目策划（项目经理）」，勿点拒绝）", "originator"},
	{"2a24_292a", "04 决定自研或者外协（研发部经理）", "originator"},
	{"8ed0_871f", "05 策划归档（项目经理）", "pm"},
}

type server struct {
	mu        sync.Mutex
	instances map[string]*instance
	contract  string
}

func newServer() *server {
	return &server{
		instances: map[string]*instance{},
		contract:  env("MOCK_CONTRACT_INSTANCE", "okeiHcI-RTukhrsTmLcIpw05041796116798"),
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
	def := nodes[node]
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
		inst.Node = len(nodes)
		return true
	}
	inst.Node++
	if inst.Node >= len(nodes) {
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
		inst := &instance{
			ID: id, Title: "mock提交的04_项目策划流程", Status: "RUNNING",
			BusinessID: "MOCK-BIZ-" + strconv.FormatInt(time.Now().Unix(), 10),
			OriginatorID: req.OriginatorUserID, CreateTime: time.Now(),
			Form: req.FormComponentValues, Node: 0, ProcessCode: req.ProcessCode,
			Operations: []operation{{UserID: req.OriginatorUserID, Date: cstNow(), Type: "START_PROCESS_INSTANCE", Result: "NONE", ShowName: "提交申请"}},
		}
		s.addTask(inst, 0)
		s.instances[id] = inst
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
		"originatorUserId": inst.OriginatorID,
		"createTime":       inst.CreateTime.In(time.FixedZone("CST", 8*3600)).Format("2006-01-02T15:04:05Z"),
		"formComponentValues": forms, "tasks": tasks, "operationRecords": ops,
	}
	if inst.FinishTime != nil {
		out["finishTime"] = inst.FinishTime.In(time.FixedZone("CST", 8*3600)).Format("2006-01-02T15:04:05Z")
	}
	return out
}

func (s *server) currentNode(inst *instance) string {
	if inst.Node >= 0 && inst.Node < len(nodes) {
		return nodes[inst.Node].Name
	}
	return ""
}

func (s *server) seedContract(w http.ResponseWriter, r *http.Request) {
	var req struct {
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
	projectCode := pick(req.ProjectCode, "MOCK_PROJECT_CODE", "26HT112-课程考核（测试）")
	contractName := pick(req.ContractName, "MOCK_CONTRACT_NAME", "课程考核管理系统")
	customer := pick(req.Customer, "MOCK_CUSTOMER", "陆军工程大学")
	amount := pick(req.Amount, "MOCK_CONTRACT_AMOUNT", "996000")
	pmID := pick(req.PMID, "MOCK_PM_ID", "17361269875072498")
	pmName := pick(req.PMName, "MOCK_PM_NAME", "朱凯亮")
	draft := pick(req.DraftURL, "MOCK_CONTRACT_DRAFT_URL", "https://files.nwbd.net/projects/01M8REEQVX5NTY6EZT9N1VX2FE")

	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	inst := &instance{
		ID: s.contract, Title: "刘玉婷提交的03_销售合同签订", Status: "COMPLETED", Result: "agree",
		BusinessID: "MOCK-CONTRACT-BIZ", OriginatorID: "17125394869227702", CreateTime: now,
		FinishTime: &now, Node: len(nodes),
		ProcessCode: env("MOCK_CONTRACT_PROCESS_CODE", "PROC-ACB82876-19CB-4B99-8FF1-8CAB8EB0223F"),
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
	writeJSON(w, map[string]any{"ok": true, "instance_id": inst.ID})
}

// reset 清空全部实例，方便重新开始测试。
func (s *server) reset(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.instances = map[string]*instance{}
	writeJSON(w, map[string]any{"ok": true})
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
		out = append(out, map[string]any{
			"id": inst.ID, "title": inst.Title, "status": inst.Status, "result": inst.Result,
			"node": s.currentNode(inst), "node_index": inst.Node,
			"create_time": inst.CreateTime.In(time.FixedZone("CST", 8*3600)).Format("2006-01-02T15:04:05Z"),
			"form": inst.Form, "tasks": inst.Tasks, "operations": inst.Operations,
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

const uiHTML = `<!doctype html>
<html lang="zh-CN"><head><meta charset="utf-8"><title>审批模拟控制台</title>
<style>
body{font-family:system-ui,-apple-system,"Segoe UI",sans-serif;margin:24px;background:#f6f7f9;color:#1f2937}
h1{font-size:20px;margin:0 0 16px}
.card{background:#fff;border:1px solid #e5e7eb;border-radius:10px;padding:16px;margin-bottom:14px}
.title{font-weight:600;margin-bottom:6px}
.meta{color:#6b7280;font-size:12px;margin-bottom:8px}
button{margin:0 6px 6px 0;padding:6px 12px;border:1px solid #d1d5db;border-radius:6px;background:#fff;cursor:pointer}
button.primary{background:#2563eb;color:#fff;border-color:#2563eb}
button.danger{color:#b91c1c;border-color:#fecaca;background:#fef2f2}
pre{background:#f9fafb;border:1px solid #e5e7eb;border-radius:8px;padding:8px;font-size:11px;max-height:180px;overflow:auto}
.empty{color:#6b7280}
</style></head><body>
<h1>审批模拟控制台</h1>
<div style="margin-bottom:14px">
  <button class="primary" onclick="seed()">种子 03 合同</button>
  <button onclick="load()">刷新</button>
  <span class="meta" id="msg"></span>
</div>
<div id="list" class="empty">加载中…</div>
<script>
async function api(url, opt){const r=await fetch(url,opt);if(!r.ok){document.getElementById('msg').textContent=await r.text();return null}return r.json()}
async function seed(){const r=await api('/mock/seed-contract',{method:'POST'});if(r){document.getElementById('msg').textContent='已种子合同：'+r.instance_id;load()}}
async function act(id,action){const r=await api('/mock/instances/'+encodeURIComponent(id)+'/'+action,{method:'POST'});if(r){document.getElementById('msg').textContent=action+' 成功';load()}}
async function setForm(id){const name=prompt('表单字段名');if(!name)return;const value=prompt('新的值');if(value===null)return;const r=await api('/mock/instances/'+encodeURIComponent(id)+'/form',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({name,value})});if(r){document.getElementById('msg').textContent='表单已更新';load()}}
async function load(){
  const data=await api('/mock/instances');if(!data)return;
  const list=document.getElementById('list');list.className='';
  if(!data.instances.length){list.className='empty';list.textContent='还没有实例，先种子 03 合同。';return}
  list.innerHTML=data.instances.map(i=>{
    const form=(i.form||[]).filter(f=>f.name).map(f=>f.name+' = '+(f.value||'')).join('\n');
    return '<div class="card"><div class="title">'+i.title+'</div>'+
      '<div class="meta">'+i.id+' · '+i.status+' '+(i.result||'')+' · 当前：'+(i.node||'已结束')+'</div>'+
      '<div><button class="primary" onclick="act(\''+i.id+'\',\'advance\')">同意当前节点</button>'+
      '<button onclick="act(\''+i.id+'\',\'return\')">03 退回 02</button>'+
      '<button class="danger" onclick="act(\''+i.id+'\',\'reject\')">拒绝</button>'+
      '<button class="danger" onclick="act(\''+i.id+'\',\'terminate\')">撤销</button>'+
      '<button onclick="setForm(\''+i.id+'\')">改表单</button></div>'+
      '<pre>'+form+'</pre></div>';
  }).join('');
}
load();
</script></body></html>`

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
	mux.HandleFunc("/mock/instances/", s.controlAction)
	mux.HandleFunc("/mock/instances", s.controlList)
	mux.HandleFunc("/", s.ui)
	addr := env("MOCK_ADDR", ":8788")
	log.Printf("审批模拟服务已启动 %s", addr)
	log.Fatal(http.ListenAndServe(addr, mux))
}
