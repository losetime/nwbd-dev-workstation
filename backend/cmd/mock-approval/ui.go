package main

// uiHTML2 是开发工具风格的控制台页面：以项目为出发点，审批挂在项目下。
const uiHTML2 = `<!doctype html>
<html lang="zh-CN">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Mock Approval Console</title>
<style>
:root{
  --bg:#0d1117;--panel:#161b22;--panel2:#1c2128;--line:#30363d;
  --text:#c9d1d9;--muted:#8b949e;--accent:#58a6ff;
  --green:#3fb950;--red:#f85149;--amber:#d29922;
}
*{box-sizing:border-box}
html,body{height:100%}
body{margin:0;background:var(--bg);color:var(--text);font:13px/1.45 -apple-system,BlinkMacSystemFont,"Segoe UI","Microsoft YaHei",sans-serif}
button{font:inherit;cursor:pointer}
header{height:48px;display:flex;align-items:center;justify-content:space-between;padding:0 14px;border-bottom:1px solid var(--line);background:var(--panel)}
.brand{display:flex;align-items:center;gap:8px;font-weight:600;letter-spacing:.04em}
.brand .dot{width:8px;height:8px;border-radius:50%;background:var(--green);box-shadow:0 0 8px var(--green)}
.brand .ver{color:var(--muted);font-weight:400;font-size:11px}
.hactions{display:flex;align-items:center;gap:10px}
.switch{display:flex;align-items:center;gap:6px;color:var(--muted);font-size:12px;user-select:none}
.btn{background:var(--panel2);color:var(--text);border:1px solid var(--line);border-radius:6px;padding:5px 10px;font-size:12px}
.btn:hover{border-color:#484f58}
.btn.primary{background:#1f6feb;border-color:#1f6feb;color:#fff}
.btn.primary:hover{background:#388bfd}
.btn.warn{color:var(--amber);border-color:#5c4813;background:#2a2110}
.btn.danger{color:var(--red);border-color:#5c1f1f;background:#2a1215}
.btn.small{padding:3px 8px;font-size:11px}
.link{background:none;border:0;color:var(--accent);padding:0 2px;font-size:11px}
main{display:grid;grid-template-columns:280px 1fr;height:calc(100vh - 48px);overflow:hidden}
aside{border-right:1px solid var(--line);display:flex;flex-direction:column;min-height:0;background:var(--panel)}
.tabs{display:flex;gap:4px;padding:8px;border-bottom:1px solid var(--line);flex-wrap:wrap}
.tab{background:transparent;border:1px solid transparent;color:var(--muted);padding:4px 8px;border-radius:6px;font-size:11px}
.tab.on{color:var(--text);border-color:var(--line);background:var(--panel2)}
.list{overflow:auto;flex:1}
.item{padding:10px 12px;border-bottom:1px solid var(--line);cursor:pointer}
.item:hover{background:var(--panel2)}
.item.active{background:#1f2630;box-shadow:inset 2px 0 0 var(--accent)}
.irow{display:flex;align-items:center;justify-content:space-between;gap:6px;margin-bottom:3px}
.icode{font-family:ui-monospace,SFMono-Regular,Consolas,monospace;font-size:11.5px;color:var(--accent);font-weight:600}
.iname{font-size:12.5px;margin-bottom:4px;white-space:nowrap;overflow:hidden;text-overflow:ellipsis}
.imeta{display:flex;align-items:center;gap:6px;color:var(--muted);font-size:10.5px;flex-wrap:wrap}
.chip{display:inline-block;border:1px solid var(--line);border-radius:10px;padding:1px 7px;font-size:10.5px;color:var(--muted)}
.chip.run{color:var(--green);border-color:#1f4d2b;background:#0f2417}
.chip.done{color:#8b949e}
.chip.bad{color:var(--red);border-color:#5c1f1f;background:#2a1215}
.chip.small{font-size:9.5px;padding:0 5px}
.side-foot{padding:9px 12px;border-top:1px solid var(--line);color:#6e7681;font-size:10.5px;line-height:1.5}
.detail{overflow:auto;padding:16px 18px}
.empty{color:var(--muted);padding:40px;text-align:center}
.dhead{display:flex;justify-content:space-between;gap:12px;align-items:flex-start;margin-bottom:10px;flex-wrap:wrap}
.dtitle{font-size:17px;font-weight:600}
.did{font-family:ui-monospace,SFMono-Regular,Consolas,monospace;font-size:10.5px;color:#6e7681;margin-top:4px;line-height:1.6}
.dactions{display:flex;align-items:center;gap:8px;flex-wrap:wrap}
.pmeta{display:grid;grid-template-columns:repeat(4,minmax(120px,1fr));gap:8px;margin:10px 0 14px}
.pcell{border:1px solid var(--line);background:var(--panel);border-radius:7px;padding:7px 10px;min-width:0}
.pcell .k{font-size:10px;color:var(--muted);letter-spacing:.04em;margin-bottom:2px}
.pcell .v{font-size:12px;white-space:nowrap;overflow:hidden;text-overflow:ellipsis}
.sectitle{font-size:11px;color:var(--muted);letter-spacing:.06em;margin:12px 0 7px}
.approval{border:1px solid var(--line);border-radius:9px;background:var(--panel);margin-bottom:9px;overflow:hidden}
.approval.open{border-color:#2b4b75}
.approval .ahead{display:flex;align-items:center;gap:9px;padding:9px 11px;flex-wrap:wrap;cursor:pointer}
.approval .ahead:hover{background:var(--panel2)}
.atype{font-size:11px;font-weight:600;color:var(--accent);background:rgba(88,166,255,.1);border:1px solid #1f3d61;border-radius:5px;padding:1px 6px;white-space:nowrap}
.atype.contract{color:#d2a8ff;border-color:#3c2b5f;background:rgba(188,140,255,.1)}
.atype.plan{color:#58a6ff}
.atype.procurement{color:var(--amber);border-color:#5c4813;background:#2a2110}
.atype.change{color:#7ee787;border-color:#1f4d2b;background:#0f2417}
.atitle{font-size:12.5px;flex:1;min-width:160px}
.anode{font-size:10.5px;color:var(--muted)}
.abody{padding:0 11px 11px;border-top:1px solid var(--line)}
.stepper{display:flex;gap:0;margin:10px 0 2px;border:1px solid var(--line);border-radius:8px;overflow:hidden;background:var(--panel)}
.step{flex:1;padding:7px 9px;border-right:1px solid var(--line);position:relative;min-width:0}
.step:last-child{border-right:0}
.step .sdot{width:18px;height:18px;border-radius:50%;border:1px solid var(--line);display:flex;align-items:center;justify-content:center;font-size:10px;color:var(--muted);margin-bottom:4px}
.step .slabel{font-size:11px;color:var(--muted);white-space:nowrap;overflow:hidden;text-overflow:ellipsis}
.step .suser{font-size:10px;color:#6e7681;min-height:14px;white-space:nowrap;overflow:hidden;text-overflow:ellipsis}
.step.done .sdot{border-color:#1f4d2b;background:#0f2417;color:var(--green)}
.step.done .slabel{color:var(--text)}
.step.cur{background:#161f2e}
.step.cur .sdot{border-color:var(--accent);color:var(--accent);box-shadow:0 0 8px rgba(88,166,255,.35)}
.step.cur .slabel{color:var(--accent)}
.actions{display:flex;gap:8px;flex-wrap:wrap;margin:10px 0 12px}
.section{border:1px solid var(--line);border-radius:8px;background:var(--panel2);margin-top:10px}
.shead{padding:7px 11px;border-bottom:1px solid var(--line);font-size:10.5px;color:var(--muted);letter-spacing:.06em;text-transform:uppercase}
.form{padding:7px 11px}
.frow{display:grid;grid-template-columns:180px 1fr 52px;gap:8px;align-items:center;padding:4px 0}
.fname{color:var(--muted);font-size:11.5px;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
.finput{background:#0d1117;border:1px solid var(--line);color:var(--text);border-radius:5px;padding:5px 8px;font:12px ui-monospace,SFMono-Regular,Consolas,monospace;min-width:0}
.finput:focus{outline:none;border-color:var(--accent)}
.timeline{padding:7px 11px 10px;max-height:280px;overflow:auto}
.op{display:grid;grid-template-columns:82px 1fr;gap:8px;padding:6px 0;border-bottom:1px dashed #21262d}
.op:last-child{border-bottom:0}
.otime{color:#6e7681;font-size:10.5px;font-family:ui-monospace,SFMono-Regular,Consolas,monospace}
.obody{font-size:11.5px}
.oremark{color:var(--muted);font-size:10.5px;margin-top:2px}
.op.redirect .obody b{color:var(--red)}
.muted{color:var(--muted)}
.pad{padding:9px 11px}
.overlay{position:fixed;inset:0;background:rgba(0,0,0,.55);display:flex;align-items:center;justify-content:center;z-index:20}
.modal{width:520px;max-width:calc(100vw - 32px);background:var(--panel);border:1px solid var(--line);border-radius:10px;padding:16px}
.modal h3{margin:0 0 12px;font-size:14px}
.mrow{display:grid;grid-template-columns:110px 1fr;gap:8px;align-items:center;margin-bottom:8px}
.mrow label{color:var(--muted);font-size:11.5px}
.mrow input{background:#0d1117;border:1px solid var(--line);color:var(--text);border-radius:5px;padding:6px 8px;font-size:12px}
.mfoot{display:flex;justify-content:flex-end;gap:8px;margin-top:14px}
.toast{position:fixed;right:18px;bottom:18px;background:var(--panel2);border:1px solid var(--line);border-left:3px solid var(--accent);border-radius:6px;padding:8px 12px;font-size:12px;opacity:0;transform:translateY(8px);transition:.18s;pointer-events:none;max-width:360px;z-index:30}
.toast.show{opacity:1;transform:translateY(0)}
.toast.err{border-left-color:var(--red)}
.hidden{display:none!important}
@media (max-width:860px){
  main{grid-template-columns:1fr;height:auto}
  aside{max-height:38vh;border-right:0;border-bottom:1px solid var(--line)}
  .detail{padding:12px}
  .pmeta{grid-template-columns:repeat(2,minmax(110px,1fr))}
  .frow{grid-template-columns:110px 1fr 48px}
}
</style>
</head>
<body>
<header>
  <div class="brand"><span class="dot"></span>MOCK APPROVAL <span class="ver">local · 按项目</span></div>
  <div class="hactions">
    <span class="muted" id="stat">0 个项目</span>
    <label class="switch"><input type="checkbox" id="auto" checked>自动刷新</label>
    <button class="btn" id="refresh">刷新</button>
    <button class="btn primary" id="seedBtn">种子合同</button>
    <button class="btn danger" id="clearBtn">清空全部</button>
  </div>
</header>
<main>
  <aside>
    <div class="tabs" id="tabs"></div>
    <div class="list" id="projects"></div>
    <div class="side-foot">审批按项目归集：合同建项目，策划 / 采购 / 变更审批通过项目编号或合同实例号挂到同一个项目下。</div>
  </aside>
  <section class="detail" id="detail"><div class="empty">选择左侧项目</div></section>
</main>
<div class="toast" id="toast"></div>
<div class="overlay hidden" id="overlay">
  <div class="modal">
    <h3>种子合同（新建项目）</h3>
    <div class="mrow"><label>项目代号</label><input id="s-code" value="26HT900"></div>
    <div class="mrow"><label>合同实例 ID</label><input id="s-instance" placeholder="留空自动生成唯一实例"></div>
    <div class="mrow"><label>合同名称</label><input id="s-name" value="课程考核管理系统（演示）"></div>
    <div class="mrow"><label>甲方单位</label><input id="s-customer" value="陆军工程大学"></div>
    <div class="mrow"><label>合同金额</label><input id="s-amount" value="996000"></div>
    <div class="mrow"><label>项目经理 ID</label><input id="s-pmid" value="17361269875072498"></div>
    <div class="mrow"><label>项目经理</label><input id="s-pmname" value="朱凯亮"></div>
    <div class="mrow"><label>初稿地址</label><input id="s-draft" placeholder="留空则从项目「售前与合同签订」目录自动挑"></div>
    <div class="mfoot">
      <button class="btn" id="seedCancel">取消</button>
      <button class="btn primary" id="seedSubmit">种子</button>
    </div>
  </div>
</div>
<script>
var NAMES={"016521436326414312":"杨盼盼","17361269875072498":"朱凯亮","17125394869227702":"刘玉婷","1742261663397507":"张小利","1104690064793657":"张静","114941151929653373":"生晓民","system":"系统"};
var NODES=[{k:"01",label:"发起"},{k:"02",label:"项目策划"},{k:"03",label:"评审"},{k:"04",label:"决策"},{k:"05",label:"归档"}];
var KINDS={contract:{label:"03 合同",cls:"contract"},plan:{label:"04 策划",cls:"plan"},procurement:{label:"采购",cls:"procurement"},change:{label:"变更",cls:"change"},other:{label:"审批",cls:""}};
var state={projects:[],selectedProject:"",selectedInstance:"",filter:"all",auto:true,timer:null,selectInstanceAfterLoad:""};
function $(id){return document.getElementById(id)}
function esc(v){return String(v==null?"":v).replace(/[&<>"']/g,function(c){return {"&":"&amp;","<":"&lt;",">":"&gt;",'"':"&quot;","'":"&#39;"}[c]})}
function who(id){return NAMES[id]||id||"—"}
function fmt(t){return t?String(t).slice(5,16).replace("T"," "):""}
function kindOf(inst){return KINDS[inst.kind]||KINDS.other}
function nodeKey(inst){return (inst.node||"").slice(0,2)}
function instNodes(inst){return (inst&&inst.nodes&&inst.nodes.length)?inst.nodes:NODES}
function nodeShort(inst){
  if(inst.status!=="RUNNING")return "";
  var k=nodeKey(inst);if(!k)return "";
  var list=instNodes(inst);
  for(var i=0;i<list.length;i++){if(list[i].k===k)return list[i].label}
  return inst.node||"";
}
function statusChip(inst){
  if(inst.status==="RUNNING")return '<span class="chip run">运行中</span>';
  if(inst.status==="TERMINATED")return '<span class="chip bad">已撤销</span>';
  if(inst.result==="refuse")return '<span class="chip bad">已拒绝</span>';
  return '<span class="chip done">已完成</span>';
}
function toast(msg,err){var el=$("toast");el.textContent=msg;el.className="toast show"+(err?" err":"");setTimeout(function(){el.className="toast"},2400)}
async function api(path,opt){var r=await fetch(path,opt);if(!r.ok){var t=await r.text();toast(t||("HTTP "+r.status),true);return null}return r.json()}
function currentProject(){return state.projects.find(function(p){return p.key===state.selectedProject})}
function currentInst(){
  var p=currentProject();if(!p)return null;
  return (p.instances||[]).find(function(i){return i.id===state.selectedInstance})||null;
}
function filteredProjects(){
  return state.projects.filter(function(p){
    if(state.filter==="running")return p.running_count>0;
    if(state.filter==="done")return p.running_count===0;
    return true;
  });
}
function renderTabs(){
  var running=state.projects.filter(function(p){return p.running_count>0}).length;
  var counts={all:state.projects.length,running:running,done:state.projects.length-running};
  var defs=[["all","全部项目",counts.all],["running","进行中",counts.running],["done","已结束",counts.done]];
  $("tabs").innerHTML=defs.map(function(d){return '<button class="tab '+(state.filter===d[0]?"on":"")+'" data-filter="'+d[0]+'">'+d[1]+' '+d[2]+'</button>'}).join("");
  var instCount=0;state.projects.forEach(function(p){instCount+=p.count||0});
  $("stat").textContent=state.projects.length+" 个项目 · "+instCount+" 个审批";
}
function renderProjects(){
  var items=filteredProjects();
  if(!items.length){
    $("projects").innerHTML='<div class="empty">暂无项目<br><span style="font-size:11px">点右上角「种子合同」新建项目</span></div>';
    return;
  }
  $("projects").innerHTML=items.map(function(p){
    var chip=p.running_count>0?'<span class="chip run">'+p.running_count+' 运行中</span>':'<span class="chip done">已结束</span>';
    var code=p.project_code||"未关联项目号";
    var meta=(p.manager?esc(who(p.manager))+" · ":"")+esc(p.count)+" 个审批";
    return '<div class="item '+(p.key===state.selectedProject?"active":"")+'" data-project="'+esc(p.key)+'">'+
      '<div class="irow"><span class="icode">'+esc(code)+'</span>'+chip+'</div>'+
      '<div class="iname">'+esc(p.name||"未命名项目")+'</div>'+
      '<div class="imeta"><span>'+meta+'</span></div>'+
    '</div>';
  }).join("");
}
function stepHTML(inst){
  var tasks=inst.tasks||[];
  var key=nodeKey(inst);
  return '<div class="stepper">'+instNodes(inst).map(function(n){
    var done=tasks.some(function(t){return (t.taskGroupName||t.TaskGroupName||"").indexOf(n.k)===0&&t.status==="COMPLETED"});
    var cur=inst.status==="RUNNING"&&key===n.k;
    var latest=tasks.filter(function(t){return (t.taskGroupName||t.TaskGroupName||"").indexOf(n.k)===0}).pop();
    var uid=latest?(latest.userId||latest.UserID||""):"";
    return '<div class="step '+(cur?"cur":done?"done":"")+'">'+
      '<div class="sdot">'+n.k+'</div><div class="slabel">'+esc(n.label)+'</div>'+
      '<div class="suser">'+(uid?esc(who(uid)):"")+'</div></div>';
  }).join("")+'</div>';
}
function actionsHTML(inst){
  if(inst.status!=="RUNNING")return '<div class="muted pad">流程已结束</div>';
  var out='<div class="actions"><button class="btn primary small" data-act="advance">同意当前节点</button>';
  if(nodeKey(inst)==="03"&&inst.kind==="plan")out+='<button class="btn warn small" data-act="return">退回 02</button>';
  out+='<button class="btn danger small" data-act="reject">拒绝</button>';
  out+='<button class="btn danger small" data-act="terminate">撤销</button></div>';
  return out;
}
function formHTML(inst){
  var fields=(inst.form||[]).filter(function(f){return f.name});
  if(!fields.length)return '<div class="muted pad">无表单字段</div>';
  return '<div class="form">'+fields.map(function(f){
    return '<div class="frow"><div class="fname" title="'+esc(f.name)+'">'+esc(f.name)+'</div>'+
      '<input class="finput" data-field="'+esc(f.name)+'" value="'+esc(f.value)+'">'+
      '<button class="btn small" data-save="'+esc(f.name)+'">保存</button></div>';
  }).join("")+'</div>';
}
function timelineHTML(inst){
  var ops=(inst.operations||[]).slice().reverse();
  if(!ops.length)return '<div class="muted pad">暂无操作</div>';
  return '<div class="timeline">'+ops.map(function(o){
    var chip=o.result&&o.result!=="NONE"?' <span class="chip small">'+esc(o.result)+'</span>':"";
    return '<div class="op '+(o.type==="REDIRECT_PROCESS"?"redirect":"")+'">'+
      '<div class="otime">'+fmt(o.date)+'</div>'+
      '<div class="obody"><b>'+esc(o.showName)+'</b> <span class="muted">'+esc(who(o.userId))+'</span>'+chip+
      (o.remark?'<div class="oremark">'+esc(o.remark)+'</div>':"")+'</div></div>';
  }).join("")+'</div>';
}
function approvalHTML(inst){
  var kind=kindOf(inst);
  var open=inst.id===state.selectedInstance;
  var short=nodeShort(inst);
  var html='<div class="approval '+(open?"open":"")+'" data-card="'+esc(inst.id)+'">'+
    '<div class="ahead" data-select-instance="'+esc(inst.id)+'">'+
      '<span class="atype '+kind.cls+'">'+esc(kind.label)+'</span>'+
      '<span class="atitle">'+esc(inst.title)+'</span>'+
      (short?'<span class="anode">当前：'+esc(short)+'</span>':"")+
      statusChip(inst)+
    '</div>';
  if(open){
    html+='<div class="abody">';
    if(inst.kind!=="contract"&&inst.tasks&&inst.tasks.length){html+=stepHTML(inst)}
    html+=actionsHTML(inst);
    html+='<div class="section"><div class="shead">表单</div>'+formHTML(inst)+'</div>';
    html+='<div class="section"><div class="shead">时间线</div>'+timelineHTML(inst)+'</div>';
    html+='</div>';
  }
  html+='</div>';
  return html;
}
function renderDetail(){
  var p=currentProject();
  if(!p){$("detail").innerHTML='<div class="empty">选择左侧项目</div>';return}
  if(!state.selectedInstance||!(p.instances||[]).some(function(i){return i.id===state.selectedInstance})){
    var pick=(p.instances||[]).find(function(i){return i.status==="RUNNING"})||(p.instances||[])[0];
    state.selectedInstance=pick?pick.id:"";
  }
  var html='<div class="dhead"><div>'+
    '<div class="dtitle">'+esc(p.name||"未命名项目")+'</div>'+
    '<div class="did">项目编号：'+esc(p.project_code||"—")+
      (p.contract_instance_id?' · 合同实例：'+esc(p.contract_instance_id):"")+'</div>'+
    '</div><div class="dactions">'+
      '<span class="chip '+(p.running_count>0?"run":"done")+'">'+(p.running_count>0?p.running_count+" 个审批运行中":"审批已结束")+'</span>'+
      '<button class="btn danger small" data-clear-project="'+esc(p.key)+'">清空此项目</button>'+
    '</div></div>';
  html+='<div class="pmeta">'+
    '<div class="pcell"><div class="k">项目经理</div><div class="v">'+esc(who(p.manager))+'</div></div>'+
    '<div class="pcell"><div class="k">客户单位</div><div class="v">'+esc(p.customer||"—")+'</div></div>'+
    '<div class="pcell"><div class="k">合同金额</div><div class="v">'+esc(p.amount||"—")+'</div></div>'+
    '<div class="pcell"><div class="k">审批数量</div><div class="v">'+esc(p.count)+' 条</div></div>'+
  '</div>';
  html+='<div class="sectitle">项目下的审批（按发生顺序）</div>';
  var list=p.instances||[];
  if(!list.length){
    html+='<div class="muted pad">该项目暂无审批实例；平台发起后会出现在这里。</div>';
  }else{
    html+=list.map(approvalHTML).join("");
  }
  html+='<div class="muted" style="font-size:11px;margin-top:10px">点击任意审批卡片查看表单、节点、时间线并操作；清空按项目整体清理，不影响其他项目。</div>';
  $("detail").innerHTML=html;
}
function render(){renderTabs();renderProjects();renderDetail()}
async function load(force){
  if(!force&&document.activeElement&&/INPUT|TEXTAREA|SELECT/.test(document.activeElement.tagName))return;
  var d=await api("/mock/instances");if(!d)return;
  state.projects=d.projects||[];
  if(state.selectInstanceAfterLoad){
    for(var i=0;i<state.projects.length;i++){
      var p=state.projects[i];
      if((p.instances||[]).some(function(x){return x.id===state.selectInstanceAfterLoad})){
        state.selectedProject=p.key;state.selectedInstance=state.selectInstanceAfterLoad;break;
      }
    }
    state.selectInstanceAfterLoad="";
  }
  var visible=filteredProjects();
  if(!state.selectedProject||!state.projects.some(function(p){return p.key===state.selectedProject})||
     !visible.some(function(p){return p.key===state.selectedProject})){
    state.selectedProject=visible[0]?visible[0].key:"";
    state.selectedInstance="";
  }
  var selected=currentProject();
  if(selected&&!(selected.instances||[]).some(function(x){return x.id===state.selectedInstance})){
    var pick=(selected.instances||[]).find(function(x){return x.status==="RUNNING"})||(selected.instances||[])[0];
    state.selectedInstance=pick?pick.id:"";
  }
  render();
}
async function act(action){
  var inst=currentInst();if(!inst)return;
  var label={advance:"同意当前节点",return:"退回 02",reject:"拒绝",terminate:"撤销"}[action]||action;
  if((action==="reject"||action==="terminate"||action==="return")&&!confirm("确定要"+label+"吗？"))return;
  var r=await api("/mock/instances/"+encodeURIComponent(inst.id)+"/"+action,{method:"POST"});
  if(r){toast(label+"成功");await load(true)}
}
async function saveField(name,input){
  var inst=currentInst();if(!inst)return;
  var r=await api("/mock/instances/"+encodeURIComponent(inst.id)+"/form",{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify({name:name,value:input.value})});
  if(r){toast("已保存："+name);await load(true)}
}
function startTimer(){
  if(state.timer)clearInterval(state.timer);
  if(state.auto)state.timer=setInterval(function(){load(false)},2000);
}
function openSeed(){$("overlay").classList.remove("hidden")}
function closeSeed(){$("overlay").classList.add("hidden")}
async function submitSeed(){
  var body={
    instance_id:$("s-instance")?$("s-instance").value.trim():"",
    project_code:$("s-code").value.trim(),
    contract_name:$("s-name").value.trim(),
    customer:$("s-customer").value.trim(),
    amount:$("s-amount").value.trim(),
    pm_id:$("s-pmid").value.trim(),
    pm_name:$("s-pmname").value.trim(),
    draft_url:$("s-draft").value.trim()
  };
  var r=await api("/mock/seed-contract",{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify(body)});
  if(r){
    closeSeed();
    toast(r.project_synced?"合同已种子并创建项目":"已种子，但项目同步失败："+(r.sync_error||""));
    state.selectInstanceAfterLoad=r.instance_id;
    state.filter="all";
    await load(true);
  }
}
$("tabs").onclick=function(e){
  var b=e.target.closest("[data-filter]");if(!b)return;
  state.filter=b.getAttribute("data-filter");
  var visible=filteredProjects();
  if(!visible.some(function(p){return p.key===state.selectedProject})){
    state.selectedProject=visible[0]?visible[0].key:"";state.selectedInstance="";
  }
  render();
};
$("projects").onclick=function(e){
  var el=e.target.closest(".item");if(!el)return;
  state.selectedProject=el.getAttribute("data-project");state.selectedInstance="";
  var p=currentProject();
  var pick=p&&((p.instances||[]).find(function(x){return x.status==="RUNNING"})||(p.instances||[])[0]);
  state.selectedInstance=pick?pick.id:"";
  render();
};
$("detail").onclick=function(e){
  var sel=e.target.closest("[data-select-instance]");
  if(sel){state.selectedInstance=sel.getAttribute("data-select-instance");render();return}
  var clr=e.target.closest("[data-clear-project]");
  if(clr){clearProject(clr.getAttribute("data-clear-project"));return}
  var a=e.target.closest("[data-act]");
  if(a){act(a.getAttribute("data-act"));return}
  var c=e.target.closest("[data-copy]");
  if(c){var id=c.getAttribute("data-copy");if(navigator.clipboard){navigator.clipboard.writeText(id).then(function(){toast("已复制")})}else{window.prompt("复制",id)}return}
  var s=e.target.closest("[data-save]");
  if(s){
    var name=s.getAttribute("data-save");
    var input=Array.prototype.slice.call($("detail").querySelectorAll("[data-field]")).find(function(el){return el.getAttribute("data-field")===name});
    if(input)saveField(name,input);
    return;
  }
};
$("refresh").onclick=function(){load(true)};
$("auto").onchange=function(e){state.auto=e.target.checked;startTimer()};
$("seedBtn").onclick=openSeed;
$("seedCancel").onclick=closeSeed;
$("seedSubmit").onclick=submitSeed;
$("clearBtn").onclick=async function(){
  if(!confirm("确定清空全部审批项目，并删除平台项目与 Nextcloud 目录？"))return;
  var r=await api("/mock/clear-all",{method:"POST"});
  if(r){
    toast(r.ok?"已清空全部实例和项目":"项目清理失败："+(r.message||""));
    state.selectedProject="";state.selectedInstance="";state.projects=[];
    await load(true);
  }
};
async function clearProject(key){
  var p=state.projects.find(function(x){return x.key===key});
  var label=p?((p.project_code?p.project_code+" ":"")+(p.name||"")+"（"+p.count+" 条审批）"):"该项目";
  if(!confirm("确定清空项目 "+label+"？\n会删除该项目下全部审批实例、平台项目数据与 Nextcloud 目录，不影响其他项目。"))return;
  var r=await api("/mock/clear-project",{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify({project_key:key})});
  if(r){
    toast(r.ok?("已清空项目（"+r.removed+" 条审批）"):("项目清理失败："+(r.message||"")));
    state.selectedProject="";state.selectedInstance="";
    await load(true);
  }
}
startTimer();
load(true);
</script>
</body>
</html>`
