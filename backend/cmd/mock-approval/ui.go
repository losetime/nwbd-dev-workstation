package main

// uiHTML2 是开发工具风格的控制台页面。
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
body{margin:0;background:var(--bg);color:var(--text);font:13px/1.45 -apple-system,BlinkMacSystemFont,"Segoe UI",sans-serif}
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
main{display:grid;grid-template-columns:340px 1fr;height:calc(100vh - 48px);overflow:hidden}
aside{border-right:1px solid var(--line);display:flex;flex-direction:column;min-height:0;background:var(--panel)}
.tabs{display:flex;gap:4px;padding:8px;border-bottom:1px solid var(--line);flex-wrap:wrap}
.tab{background:transparent;border:1px solid transparent;color:var(--muted);padding:4px 8px;border-radius:6px;font-size:11px}
.tab.on{color:var(--text);border-color:var(--line);background:var(--panel2)}
.list{overflow:auto;flex:1}
.item{padding:10px 12px;border-bottom:1px solid var(--line);cursor:pointer}
.item:hover{background:var(--panel2)}
.item.active{background:#1f2630;box-shadow:inset 2px 0 0 var(--accent)}
.ititle{font-size:12.5px;margin-bottom:4px;white-space:nowrap;overflow:hidden;text-overflow:ellipsis}
.imeta{display:flex;align-items:center;gap:6px;color:var(--muted);font-size:10.5px;flex-wrap:wrap}
.iid{font-family:ui-monospace,SFMono-Regular,Consolas,monospace;font-size:10px;color:#6e7681}
.chip{display:inline-block;border:1px solid var(--line);border-radius:10px;padding:1px 7px;font-size:10.5px;color:var(--muted)}
.chip.run{color:var(--green);border-color:#1f4d2b;background:#0f2417}
.chip.done{color:#8b949e}
.chip.bad{color:var(--red);border-color:#5c1f1f;background:#2a1215}
.chip.small{font-size:9.5px;padding:0 5px}
.detail{overflow:auto;padding:16px 18px}
.empty{color:var(--muted);padding:40px;text-align:center}
.dhead{display:flex;justify-content:space-between;gap:12px;align-items:flex-start;margin-bottom:12px}
.dtitle{font-size:16px;font-weight:600}
.did{font-family:ui-monospace,SFMono-Regular,Consolas,monospace;font-size:10.5px;color:#6e7681;margin-top:3px}
.stepper{display:flex;gap:0;margin:14px 0 6px;border:1px solid var(--line);border-radius:8px;overflow:hidden;background:var(--panel)}
.step{flex:1;padding:8px 10px;border-right:1px solid var(--line);position:relative}
.step:last-child{border-right:0}
.step .dot{width:18px;height:18px;border-radius:50%;border:1px solid var(--line);display:flex;align-items:center;justify-content:center;font-size:10px;color:var(--muted);margin-bottom:4px}
.step .slabel{font-size:11px;color:var(--muted)}
.step .suser{font-size:10px;color:#6e7681;min-height:14px}
.step.done .dot{border-color:#1f4d2b;background:#0f2417;color:var(--green)}
.step.done .slabel{color:var(--text)}
.step.cur{background:#161f2e}
.step.cur .dot{border-color:var(--accent);color:var(--accent);box-shadow:0 0 8px rgba(88,166,255,.35)}
.step.cur .slabel{color:var(--accent)}
.actions{display:flex;gap:8px;flex-wrap:wrap;margin:12px 0 16px}
.section{border:1px solid var(--line);border-radius:8px;background:var(--panel);margin-bottom:14px}
.shead{padding:8px 12px;border-bottom:1px solid var(--line);font-size:11px;color:var(--muted);letter-spacing:.06em;text-transform:uppercase}
.form{padding:8px 12px}
.frow{display:grid;grid-template-columns:180px 1fr 52px;gap:8px;align-items:center;padding:4px 0}
.fname{color:var(--muted);font-size:11.5px;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
.finput{background:#0d1117;border:1px solid var(--line);color:var(--text);border-radius:5px;padding:5px 8px;font:12px ui-monospace,SFMono-Regular,Consolas,monospace;min-width:0}
.finput:focus{outline:none;border-color:var(--accent)}
.timeline{padding:8px 12px 12px;max-height:300px;overflow:auto}
.op{display:grid;grid-template-columns:82px 1fr;gap:8px;padding:6px 0;border-bottom:1px dashed #21262d}
.op:last-child{border-bottom:0}
.otime{color:#6e7681;font-size:10.5px;font-family:ui-monospace,SFMono-Regular,Consolas,monospace}
.obody{font-size:11.5px}
.oremark{color:var(--muted);font-size:10.5px;margin-top:2px}
.op.redirect .obody b{color:var(--red)}
.muted{color:var(--muted)}
.overlay{position:fixed;inset:0;background:rgba(0,0,0,.55);display:flex;align-items:center;justify-content:center;z-index:20}
.modal{width:520px;max-width:calc(100vw - 32px);background:var(--panel);border:1px solid var(--line);border-radius:10px;padding:16px}
.modal h3{margin:0 0 12px;font-size:14px}
.mrow{display:grid;grid-template-columns:110px 1fr;gap:8px;align-items:center;margin-bottom:8px}
.mrow label{color:var(--muted);font-size:11.5px}
.mrow input{background:#0d1117;border:1px solid var(--line);color:var(--text);border-radius:5px;padding:6px 8px;font-size:12px}
.mfoot{display:flex;justify-content:flex-end;gap:8px;margin-top:14px}
.toast{position:fixed;right:18px;bottom:18px;background:var(--panel2);border:1px solid var(--line);border-left:3px solid var(--accent);border-radius:6px;padding:8px 12px;font-size:12px;opacity:0;transform:translateY(8px);transition:.18s;pointer-events:none;max-width:360px}
.toast.show{opacity:1;transform:translateY(0)}
.toast.err{border-left-color:var(--red)}
.hidden{display:none!important}
@media (max-width:820px){
  main{grid-template-columns:1fr;height:auto}
  aside{max-height:42vh;border-right:0;border-bottom:1px solid var(--line)}
  .detail{padding:12px}
  .frow{grid-template-columns:110px 1fr 48px}
}
</style>
</head>
<body>
<header>
  <div class="brand"><span class="dot"></span>MOCK APPROVAL <span class="ver">local</span></div>
  <div class="hactions">
    <span class="muted" id="stat">0 个实例</span>
    <label class="switch"><input type="checkbox" id="auto" checked>自动刷新</label>
    <button class="btn" id="refresh">刷新</button>
    <button class="btn primary" id="seedBtn">种子合同</button>
    <button class="btn danger" id="clearBtn">清空</button>
  </div>
</header>
<main>
  <aside>
    <div class="tabs" id="tabs"></div>
    <div class="list" id="list"></div>
  </aside>
  <section class="detail" id="detail"><div class="empty">选择左侧实例</div></section>
</main>
<div class="toast" id="toast"></div>
<div class="overlay hidden" id="overlay">
  <div class="modal">
    <h3>种子 03 合同</h3>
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
var state={instances:[],selected:"",filter:"all",auto:true,timer:null};
function $(id){return document.getElementById(id)}
function esc(v){return String(v==null?"":v).replace(/[&<>"']/g,function(c){return {"&":"&amp;","<":"&lt;",">":"&gt;",'"':"&quot;","'":"&#39;"}[c]})}
function who(id){return NAMES[id]||id||"—"}
function fmt(t){return t?String(t).slice(5,16).replace("T"," "):""}
function nodeKey(inst){return (inst.node||"").slice(0,2)}
function instNodes(inst){return (inst&&inst.nodes&&inst.nodes.length)?inst.nodes:NODES}
function nodeShort(inst){var k=nodeKey(inst);if(!k)return '已结束';var list=instNodes(inst);for(var i=0;i<list.length;i++){if(list[i].k===k)return list[i].label}return inst.node}
function statusChip(inst){
  if(inst.status==="RUNNING")return '<span class="chip run">运行中</span>';
  if(inst.status==="TERMINATED")return '<span class="chip bad">已撤销</span>';
  if(inst.result==="refuse")return '<span class="chip bad">已拒绝</span>';
  return '<span class="chip done">已完成</span>';
}
function toast(msg,err){var el=$("toast");el.textContent=msg;el.className="toast show"+(err?" err":"");setTimeout(function(){el.className="toast"},2200)}
async function api(path,opt){var r=await fetch(path,opt);if(!r.ok){var t=await r.text();toast(t||("HTTP "+r.status),true);return null}return r.json()}
function current(){return state.instances.find(function(i){return i.id===state.selected})}
function filtered(){
  return state.instances.filter(function(i){
    if(state.filter==="all")return true;
    if(state.filter==="running")return i.status==="RUNNING";
    if(state.filter==="completed")return i.status==="COMPLETED";
    if(state.filter==="terminated")return i.status==="TERMINATED";
    return true;
  });
}
function renderTabs(){
  var counts={all:state.instances.length,running:0,completed:0,terminated:0};
  state.instances.forEach(function(i){if(i.status==="RUNNING")counts.running++;else if(i.status==="TERMINATED")counts.terminated++;else counts.completed++});
  var defs=[["all","全部",counts.all],["running","运行中",counts.running],["completed","已完成",counts.completed],["terminated","已撤销",counts.terminated]];
  $("tabs").innerHTML=defs.map(function(d){return '<button class="tab '+(state.filter===d[0]?"on":"")+'" data-filter="'+d[0]+'">'+d[1]+' '+d[2]+'</button>'}).join("");
  $("stat").textContent=state.instances.length+" 个实例";
}
function renderList(){
  var items=filtered();
  if(!items.length){$("list").innerHTML='<div class="empty">暂无实例<br><span style="font-size:11px">点右上角「种子合同」开始</span></div>';return}
  $("list").innerHTML=items.map(function(i){
    return '<div class="item '+(i.id===state.selected?"active":"")+'" data-id="'+esc(i.id)+'">'+
      '<div class="ititle">'+esc(i.title)+'</div>'+
      '<div class="imeta">'+statusChip(i)+'<span>'+esc(nodeShort(i))+'</span><span class="iid">'+esc(i.id)+'</span></div>'+
    '</div>';
  }).join("");
}
function stepHTML(inst){
  var tasks=inst.tasks||[];
  var key=nodeKey(inst);
  return '<div class="stepper">'+instNodes(inst).map(function(n){
    var done=tasks.some(function(t){return (t.taskGroupName||"").indexOf(n.k)===0&&t.status==="COMPLETED"});
    var cur=inst.status==="RUNNING"&&key===n.k;
    var latest=tasks.filter(function(t){return (t.taskGroupName||"").indexOf(n.k)===0}).pop();
    return '<div class="step '+(cur?"cur":done?"done":"")+'">'+
      '<div class="dot">'+n.k+'</div><div class="slabel">'+n.label+'</div>'+
      '<div class="suser">'+(latest?who(latest.userId):"")+'</div></div>';
  }).join("")+'</div>';
}
function actionsHTML(inst){
  var key=nodeKey(inst);
  if(inst.status!=="RUNNING")return '<span class="muted">流程已结束</span>';
  var out='<button class="btn primary" data-act="advance">同意当前节点</button>';
  if(key==="03")out+='<button class="btn warn" data-act="return">退回 02</button>';
  out+='<button class="btn danger" data-act="reject">拒绝</button>';
  out+='<button class="btn danger" data-act="terminate">撤销</button>';
  return out;
}
function formHTML(inst){
  var fields=(inst.form||[]).filter(function(f){return f.name});
  if(!fields.length)return '<div class="muted" style="padding:10px 12px">无表单字段</div>';
  return '<div class="form">'+fields.map(function(f){
    return '<div class="frow"><div class="fname" title="'+esc(f.name)+'">'+esc(f.name)+'</div>'+
      '<input class="finput" data-field="'+esc(f.name)+'" value="'+esc(f.value)+'">'+
      '<button class="btn small" data-save="'+esc(f.name)+'">保存</button></div>';
  }).join("")+'</div>';
}
function timelineHTML(inst){
  var ops=(inst.operations||[]).slice().reverse();
  if(!ops.length)return '<div class="muted" style="padding:10px 12px">暂无操作</div>';
  return '<div class="timeline">'+ops.map(function(o){
    var chip=o.result&&o.result!=="NONE"?' <span class="chip small">'+esc(o.result)+'</span>':"";
    return '<div class="op '+(o.type==="REDIRECT_PROCESS"?"redirect":"")+'">'+
      '<div class="otime">'+fmt(o.date)+'</div>'+
      '<div class="obody"><b>'+esc(o.showName)+'</b> <span class="muted">'+who(o.userId)+'</span>'+chip+
      (o.remark?'<div class="oremark">'+esc(o.remark)+'</div>':"")+'</div></div>';
  }).join("")+'</div>';
}
function renderDetail(){
  var inst=current();
  if(!inst){$("detail").innerHTML='<div class="empty">选择左侧实例</div>';return}
  var isContract=!(inst.tasks&&inst.tasks.length);
  var html='<div class="dhead"><div><div class="dtitle">'+esc(inst.title)+'</div>'+
    '<div class="did">'+esc(inst.id)+' <button class="link" data-copy="'+esc(inst.id)+'">复制</button></div></div>'+
    '<div>'+statusChip(inst)+'</div></div>';
  if(!isContract)html+=stepHTML(inst);
  html+='<div class="actions">'+actionsHTML(inst)+'</div>';
  html+='<div class="section"><div class="shead">表单</div>'+formHTML(inst)+'</div>';
  html+='<div class="section"><div class="shead">危险操作</div><div style="padding:8px 12px;display:flex;gap:10px;align-items:center;flex-wrap:wrap"><button class="btn danger" data-clear-one="'+esc(inst.id)+'">清空此项目</button><span style="color:var(--muted);font-size:11px">清空该实例及其关联项目的数据与 Nextcloud 目录（按表单项目代号或实例号定位），不影响其他项目</span></div></div>';
  html+='<div class="section"><div class="shead">时间线</div>'+timelineHTML(inst)+'</div>';
  $("detail").innerHTML=html;
}
function render(){renderTabs();renderList();renderDetail()}
async function load(force){
  if(!force&&document.activeElement&&/INPUT|TEXTAREA|SELECT/.test(document.activeElement.tagName))return;
  var d=await api("/mock/instances");if(!d)return;
  state.instances=d.instances||[];
  if(!state.instances.some(function(i){return i.id===state.selected}))state.selected=state.instances[0]?state.instances[0].id:"";
  render();
}
async function act(action){
  var inst=current();if(!inst)return;
  var label={advance:"同意当前节点",return:"退回 02",reject:"拒绝",terminate:"撤销"}[action]||action;
  if((action==="reject"||action==="terminate"||action==="return")&&!confirm("确定要"+label+"吗？"))return;
  var r=await api("/mock/instances/"+encodeURIComponent(inst.id)+"/"+action,{method:"POST"});
  if(r){toast(label+"成功");await load(true)}
}
async function saveField(name,input){
  var inst=current();if(!inst)return;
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
  if(r){closeSeed();toast(r.project_synced?"合同已种子并创建项目":"已种子，但项目同步失败："+(r.sync_error||""));state.selected=r.instance_id;await load(true)}
}
$("tabs").onclick=function(e){var b=e.target.closest("[data-filter]");if(!b)return;state.filter=b.getAttribute("data-filter");render()};
$("list").onclick=function(e){var el=e.target.closest(".item");if(!el)return;state.selected=el.getAttribute("data-id");render()};
$("detail").onclick=function(e){
  var a=e.target.closest("[data-act]");
  if(a){act(a.getAttribute("data-act"));return}
  var o=e.target.closest("[data-clear-one]");
  if(o){clearOne(o.getAttribute("data-clear-one"));return}
  var c=e.target.closest("[data-copy]");
  if(c){var id=c.getAttribute("data-copy");if(navigator.clipboard){navigator.clipboard.writeText(id).then(function(){toast("已复制")})}else{window.prompt("复制",id)}return}
  var s=e.target.closest("[data-save]");
  if(s){var name=s.getAttribute("data-save");var input=Array.prototype.slice.call($("detail").querySelectorAll("[data-field]")).find(function(el){return el.getAttribute("data-field")===name});if(input)saveField(name,input);return}
};
$("refresh").onclick=function(){load(true)};
$("auto").onchange=function(e){state.auto=e.target.checked;startTimer()};
$("seedBtn").onclick=openSeed;
$("seedCancel").onclick=closeSeed;
$("seedSubmit").onclick=submitSeed;
$("clearBtn").onclick=async function(){
  if(!confirm("确定清空审批实例，并删除平台项目与 Nextcloud 目录？"))return;
  var r=await api("/mock/clear-all",{method:"POST"});
  if(r){toast(r.ok?"已清空实例和项目":"项目清理失败："+(r.message||""));state.selected="";await load(true)}
};
async function clearOne(id){
  var inst=current();var code="";
  if(inst&&inst.form){var f=(inst.form||[]).find(function(x){return x.name==="项目编号"});if(f)code=(f.value||"").trim()}
  var tip="确定清空该审批实例"+(code?"及其项目 "+code:"")+"的数据与 Nextcloud 目录？不影响其他项目。";
  if(!confirm(tip))return;
  var r=await api("/mock/clear-instance",{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify({instance_id:id})});
  if(r){toast(r.ok?("已清空"+(r.project_code?"项目 "+r.project_code:"实例")):("清空失败："+(r.message||"")));state.selected="";await load(true)}
}
startTimer();
load(true);
</script>
</body>
</html>`
