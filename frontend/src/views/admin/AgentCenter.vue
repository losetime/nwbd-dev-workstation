<script setup lang="ts">
/** 智能体中心：身份、流程定义、领域事件、提议与决策。 */
import { computed, onMounted, reactive, ref } from "vue";

import {
    createEvalCase,
    decideProposal,
    deleteEvalCase,
    getEvalSummary,
    getKnowledge,
    listAgents,
    listDecisions,
    listDomainEvents,
    listEvalCases,
    listEvalRuns,
    listPlaybooks,
    runEvalCase,
    setAgentStatus,
    setEvalCaseEnabled,
    type AgentItem,
    type DecisionItem,
    type DomainEvent,
    type EvalCase,
    type EvalRun,
    type EvalSummary,
    type EventSummary,
    type KnowledgeDoc,
    type KnowledgeHit,
    type PlaybookItem,
} from "@/@api/agents";
import { listProjects, type Project } from "@/@api/projects";
import { useToast } from "@/composables/useToast";

const toast = useToast();

type TabKey = "agents" | "playbooks" | "events" | "decisions" | "knowledge" | "eval";
const TABS: { key: TabKey; label: string }[] = [
    { key: "agents", label: "智能体" },
    { key: "playbooks", label: "流程" },
    { key: "events", label: "事件" },
    { key: "decisions", label: "提议" },
    { key: "knowledge", label: "知识" },
    { key: "eval", label: "评测" },
];

const tab = ref<TabKey>("agents");
const loading = ref(true);
const error = ref("");
const acting = ref("");
const projects = ref<Project[]>([]);
const selectedProject = ref("");
const knowledgeDocs = ref<KnowledgeDoc[]>([]);
const knowledgeHits = ref<KnowledgeHit[]>([]);
const knowledgeQuery = ref("");
const knowledgeLoading = ref(false);
const evalSummary = ref<EvalSummary | null>(null);
const evalLoading = ref(false);
const evalCases = ref<EvalCase[]>([]);
const evalRuns = ref<EvalRun[]>([]);
const runningCase = ref("");
const showCaseForm = ref(false);
const caseSaving = ref(false);
const newCase = reactive({
    name: "",
    kind: "weekly_report" as "weekly_report" | "review",
    description: "",
    input: "",
    expectations: "",
});

const agents = ref<AgentItem[]>([]);
const playbooks = ref<PlaybookItem[]>([]);
const events = ref<DomainEvent[]>([]);
const eventSummary = ref<EventSummary>({ total: 0, pending: 0, today: 0 });
const decisions = ref<DecisionItem[]>([]);

const ROLE_LABEL: Record<string, string> = {
    orchestrator: "流程管家",
    executor: "执行者",
    reviewer: "复核者",
};

const EVENT_LABEL: Record<string, string> = {
    "project.created": "项目创建",
    "project.status_changed": "项目状态",
    "task.created": "任务创建",
    "task.status_changed": "任务状态",
    "task.completed": "任务完成",
    "task.artifact_uploaded": "产出上传",
    "milestone.plan_saved": "节点计划",
    "milestone.updated": "里程碑更新",
    "timesheet.saved": "工时确认",
    "approval.status_changed": "审批状态",
    "eval.started": "评测开始",
    "eval.completed": "评测完成",
    "eval.health_blocked": "评测拦截自动推进",
};

const pendingDecisions = computed(() => decisions.value.filter((d) => d.status === "提议").length);

async function load(): Promise<void> {
    loading.value = true;
    error.value = "";
    try {
        const [a, p, e, d, pr] = await Promise.all([
            listAgents(),
            listPlaybooks(),
            listDomainEvents(),
            listDecisions(),
            listProjects(),
        ]);
        agents.value = a.items;
        playbooks.value = p.items;
        events.value = e.items;
        eventSummary.value = e.summary;
        decisions.value = d.items;
        projects.value = pr;
        if (!selectedProject.value && pr.length) selectedProject.value = pr[0].id;
    } catch (err) {
        error.value = err instanceof Error ? err.message : "加载失败";
    } finally {
        loading.value = false;
    }
    if (tab.value === "knowledge" && selectedProject.value) {
        await loadKnowledge();
    }
}

async function selectTab(key: TabKey): Promise<void> {
    tab.value = key;
    if (key === "knowledge") await loadKnowledge();
    if (key === "eval") await loadEval();
}

async function loadKnowledge(): Promise<void> {
    if (!selectedProject.value) return;
    knowledgeLoading.value = true;
    try {
        const data = await getKnowledge(selectedProject.value, knowledgeQuery.value.trim());
        knowledgeDocs.value = data.docs;
        knowledgeHits.value = data.hits;
    } catch (err) {
        toast.error(err instanceof Error ? err.message : "读取知识库失败");
    } finally {
        knowledgeLoading.value = false;
    }
}

async function loadEval(): Promise<void> {
    evalLoading.value = true;
    try {
        const [summary, cases, runs] = await Promise.all([
            getEvalSummary(),
            listEvalCases(),
            listEvalRuns("", 20),
        ]);
        evalSummary.value = summary;
        evalCases.value = cases.items;
        evalRuns.value = runs.items;
    } catch (err) {
        toast.error(err instanceof Error ? err.message : "读取评测数据失败");
    } finally {
        evalLoading.value = false;
    }
}

async function runCase(item: EvalCase): Promise<void> {
    runningCase.value = item.id;
    try {
        await runEvalCase(item.id);
        toast.success(`已排入队列：${item.name}`);
        window.setTimeout(() => void loadEval(), 15000);
        await loadEval();
    } catch (err) {
        toast.error(err instanceof Error ? err.message : "排队失败");
    } finally {
        runningCase.value = "";
    }
}

async function runAllCases(): Promise<void> {
    const enabled = evalCases.value.filter((c) => c.enabled);
    if (!enabled.length) {
        toast.error("没有启用的用例");
        return;
    }
    try {
        for (const item of enabled) {
            await runEvalCase(item.id);
        }
        toast.success(`已排入 ${enabled.length} 条用例`);
        window.setTimeout(() => void loadEval(), 20000);
        await loadEval();
    } catch (err) {
        toast.error(err instanceof Error ? err.message : "排队失败");
    }
}

async function toggleCase(item: EvalCase): Promise<void> {
    try {
        await setEvalCaseEnabled(item.id, !item.enabled);
        await loadEval();
    } catch (err) {
        toast.error(err instanceof Error ? err.message : "操作失败");
    }
}

async function removeCase(item: EvalCase): Promise<void> {
    if (!window.confirm(`删除用例「${item.name}」及其执行记录？`)) return;
    try {
        await deleteEvalCase(item.id);
        toast.success("已删除");
        await loadEval();
    } catch (err) {
        toast.error(err instanceof Error ? err.message : "删除失败");
    }
}

async function saveCase(): Promise<void> {
    if (!newCase.name.trim()) {
        toast.error("请填写用例名称");
        return;
    }
    let input: Record<string, unknown>;
    let expectations: Record<string, unknown>;
    try {
        input = JSON.parse(newCase.input || "{}") as Record<string, unknown>;
        expectations = JSON.parse(newCase.expectations || "{}") as Record<string, unknown>;
    } catch {
        toast.error("输入或预期不是合法 JSON");
        return;
    }
    caseSaving.value = true;
    try {
        await createEvalCase({
            name: newCase.name.trim(),
            kind: newCase.kind,
            description: newCase.description.trim(),
            input,
            expectations,
        });
        toast.success("用例已创建");
        newCase.name = "";
        newCase.description = "";
        newCase.input = "";
        newCase.expectations = "";
        showCaseForm.value = false;
        await loadEval();
    } catch (err) {
        toast.error(err instanceof Error ? err.message : "保存失败");
    } finally {
        caseSaving.value = false;
    }
}

function caseKindLabel(kind: string): string {
    return kind === "weekly_report" ? "周报生成" : kind === "review" ? "复核判断" : kind;
}

function failedChecks(run: EvalRun): string[] {
    return (run.checks ?? []).filter((c) => !c.passed).map((c) => c.name + (c.detail ? `（${c.detail}）` : ""));
}

function fmtScore(value: number): string {
    return Number.isFinite(value) ? value.toFixed(1) : "0.0";
}

function sourceLabel(type: string): string {
    switch (type) {
        case "project_plan":
            return "项目策划书";
        case "weekly_report":
            return "项目周报";
        case "task_result":
            return "任务结果";
        case "decision":
            return "智能体提议";
        default:
            return type;
    }
}

async function toggleAgent(agent: AgentItem): Promise<void> {
    const next = agent.status === "启用" ? "停用" : "启用";
    acting.value = agent.id;
    try {
        await setAgentStatus(agent.id, next);
        toast.success(`${agent.name} 已${next}`);
        await load();
    } catch (err) {
        toast.error(err instanceof Error ? err.message : "操作失败");
    } finally {
        acting.value = "";
    }
}

async function decide(item: DecisionItem, status: "已批准" | "已拒绝"): Promise<void> {
    acting.value = item.id;
    try {
        await decideProposal(item.id, status);
        toast.success(status === "已批准" ? "已批准，后台执行中" : "已拒绝");
        await load();
    } catch (err) {
        toast.error(err instanceof Error ? err.message : "操作失败");
    } finally {
        acting.value = "";
    }
}

function fmtTime(value?: string | null): string {
    if (!value) return "—";
    const d = new Date(value);
    if (Number.isNaN(d.getTime())) return value.slice(0, 19).replace("T", " ");
    return d.toLocaleString("zh-CN", { hour12: false });
}

function statusTone(status: string): string {
    if (status === "启用" || status === "已批准" || status === "已执行" || status === "完成" || status === "通过") {
        return "border-emerald-600/30 bg-emerald-50 text-emerald-700";
    }
    if (status === "停用" || status === "已拒绝" || status === "失败" || status === "错误") {
        return "border-accent/40 bg-accent-soft text-accent";
    }
    if (status === "提议" || status === "待执行" || status === "执行中") return "border-amber-500/40 bg-amber-50 text-amber-700";
    return "border-line bg-paper text-ink-faint";
}

function riskTone(level: string): string {
    if (level === "L1" || level === "L0") return "border-emerald-600/30 bg-emerald-50 text-emerald-700";
    if (level === "L2") return "border-amber-500/40 bg-amber-50 text-amber-700";
    return "border-accent/40 bg-accent-soft text-accent";
}

function policyNumber(book: PlaybookItem, key: string): string {
    const value = book.gate_policy?.[key];
    return typeof value === "number" ? `${value}` : "—";
}

function policyStages(book: PlaybookItem, key: string): string {
    const value = book.gate_policy?.[key];
    return Array.isArray(value) && value.length ? value.join("、") : "无";
}

interface DraftTask {
    name: string;
    task_type_code?: string;
    estimate_hours?: number;
}

/** 提议里附带的待生成任务（批准前预览）。 */
function draftTasks(item: DecisionItem): DraftTask[] {
    const raw = item.payload?.tasks;
    if (!Array.isArray(raw)) return [];
    return raw
        .filter((t): t is DraftTask => !!t && typeof t === "object" && typeof (t as DraftTask).name === "string")
        .slice(0, 12);
}

onMounted(() => {
    void load();
});
</script>

<template>
    <section class="mx-auto max-w-[1180px]">
        <header class="flex flex-wrap items-end justify-between gap-3">
            <div>
                <h1 class="font-display text-[24px] leading-tight tracking-tight text-ink">智能体中心</h1>
                <p class="mt-1 text-[11.5px] text-ink-faint">
                    平台内置智能体的身份、流程定义、领域事件与提议记录。提议批准后由 worker 开启阶段并按 playbook 生成任务。
                </p>
            </div>
            <button class="btn-quiet !py-1.5 text-[12px]" type="button" @click="load">刷新</button>
        </header>

        <div class="mt-4 flex flex-wrap items-center gap-1 border-b border-line">
            <button
                v-for="t in TABS"
                :key="t.key"
                class="px-3 py-2 text-[12.5px] transition-colors"
                :class="tab === t.key ? 'border-b-2 border-accent text-ink' : 'text-ink-soft hover:text-ink'"
                type="button"
                @click="selectTab(t.key)"
            >
                {{ t.label }}
                <span v-if="t.key === 'decisions' && pendingDecisions" class="ml-1 text-[10.5px] text-accent">
                    {{ pendingDecisions }}
                </span>
            </button>
        </div>

        <p v-if="error" class="mt-3 border border-accent/30 bg-accent-soft/60 px-4 py-2 text-[12px] text-accent">
            {{ error }}
        </p>

        <div v-if="loading" class="mt-4 border border-line bg-white px-5 py-16 text-center text-[12.5px] text-ink-faint">
            正在加载…
        </div>

        <template v-else>
            <!-- 智能体 -->
            <div v-if="tab === 'agents'" class="mt-4 shell-card">
                <div class="overflow-x-auto">
                    <table class="w-full min-w-[860px] text-[12px]">
                        <thead class="border-b border-line bg-white text-left text-[10.5px] tracking-[0.06em] text-ink-faint uppercase">
                            <tr>
                                <th class="px-4 py-2 font-medium">名称</th>
                                <th class="px-4 py-2 font-medium">角色</th>
                                <th class="px-4 py-2 font-medium">能力</th>
                                <th class="px-4 py-2 font-medium">模型</th>
                                <th class="px-4 py-2 font-medium">并发</th>
                                <th class="px-4 py-2 font-medium">状态</th>
                                <th class="px-4 py-2 font-medium">操作</th>
                            </tr>
                        </thead>
                        <tbody class="divide-y divide-line">
                            <tr v-for="agent in agents" :key="agent.id" class="bg-white">
                                <td class="px-4 py-2.5 text-ink"><b>{{ agent.name }}</b></td>
                                <td class="px-4 py-2.5 text-ink-soft">{{ ROLE_LABEL[agent.role] || agent.role }}</td>
                                <td class="px-4 py-2.5 text-ink-soft">
                                    <span v-for="cap in agent.capabilities" :key="cap" class="mr-1 inline-block border border-line bg-paper px-1.5 py-0.5 font-mono text-[10.5px]">
                                        {{ cap }}
                                    </span>
                                </td>
                                <td class="px-4 py-2.5 font-mono text-[11px] text-ink-soft">
                                    {{ agent.model_provider }} / {{ agent.model_name }}
                                </td>
                                <td class="px-4 py-2.5 text-ink-soft">{{ agent.concurrency }}</td>
                                <td class="px-4 py-2.5">
                                    <span class="border px-1.5 py-0.5 text-[10.5px]" :class="statusTone(agent.status)">{{ agent.status }}</span>
                                </td>
                                <td class="px-4 py-2.5">
                                    <button
                                        class="btn-quiet !px-2 !py-0.5 text-[11px]"
                                        type="button"
                                        :disabled="acting === agent.id"
                                        @click="toggleAgent(agent)"
                                    >
                                        {{ agent.status === "启用" ? "停用" : "启用" }}
                                    </button>
                                </td>
                            </tr>
                        </tbody>
                    </table>
                </div>
            </div>

            <!-- 流程 -->
            <div v-else-if="tab === 'playbooks'" class="mt-4 grid gap-3 lg:grid-cols-2">
                <article v-for="book in playbooks" :key="book.id" class="shell-card px-5 py-4">
                    <header class="flex flex-wrap items-center justify-between gap-2">
                        <div class="flex items-center gap-2">
                            <h3 class="font-display text-[15px] text-ink">{{ book.project_type }}</h3>
                            <span class="border border-line bg-paper px-1.5 py-0.5 text-[10.5px] text-ink-soft">v{{ book.version }}</span>
                            <span class="border px-1.5 py-0.5 text-[10.5px]" :class="statusTone(book.status)">{{ book.status }}</span>
                        </div>
                        <span class="text-[10.5px] text-ink-faint">{{ book.stages.length }} 个阶段</span>
                    </header>
                    <div class="mt-3 flex flex-wrap gap-1.5">
                        <span v-for="stage in book.stages" :key="stage.key" class="border border-line bg-white px-2 py-0.5 text-[11px] text-ink-soft">
                            {{ stage.name }}
                        </span>
                    </div>
                    <dl class="mt-3 divide-y divide-line border-t border-line text-[11.5px]">
                        <div class="flex justify-between py-1.5">
                            <dt class="text-ink-faint">L1 自动（金额上限）</dt>
                            <dd class="text-ink-soft">{{ policyNumber(book, "l1_max_amount") }} 万</dd>
                        </div>
                        <div class="flex justify-between py-1.5">
                            <dt class="text-ink-faint">L2 项目经理（金额上限）</dt>
                            <dd class="text-ink-soft">{{ policyNumber(book, "l2_max_amount") }} 万</dd>
                        </div>
                        <div class="flex justify-between py-1.5">
                            <dt class="text-ink-faint">关键阶段</dt>
                            <dd class="text-ink-soft">{{ policyStages(book, "critical_stages") }}</dd>
                        </div>
                        <div class="flex justify-between py-1.5">
                            <dt class="text-ink-faint">中等阶段</dt>
                            <dd class="text-ink-soft">{{ policyStages(book, "medium_stages") }}</dd>
                        </div>
                    </dl>
                </article>
                <p v-if="!playbooks.length" class="text-[12px] text-ink-faint">还没有流程定义。</p>
            </div>

            <!-- 事件 -->
            <div v-else-if="tab === 'events'" class="mt-4">
                <div class="grid gap-3 sm:grid-cols-3">
                    <div class="shell-card px-4 py-3">
                        <p class="text-[11px] text-ink-faint">事件总数</p>
                        <p class="mt-1 font-display text-[24px] leading-none text-ink">{{ eventSummary.total }}</p>
                    </div>
                    <div class="shell-card px-4 py-3">
                        <p class="text-[11px] text-ink-faint">待处理</p>
                        <p class="mt-1 font-display text-[24px] leading-none" :class="eventSummary.pending ? 'text-amber-700' : 'text-ink'">
                            {{ eventSummary.pending }}
                        </p>
                    </div>
                    <div class="shell-card px-4 py-3">
                        <p class="text-[11px] text-ink-faint">今日新增</p>
                        <p class="mt-1 font-display text-[24px] leading-none text-ink">{{ eventSummary.today }}</p>
                    </div>
                </div>
                <div class="mt-3 shell-card overflow-x-auto">
                    <table class="w-full min-w-[900px] text-[12px]">
                        <thead class="border-b border-line bg-white text-left text-[10.5px] tracking-[0.06em] text-ink-faint uppercase">
                            <tr>
                                <th class="px-4 py-2 font-medium">时间</th>
                                <th class="px-4 py-2 font-medium">类型</th>
                                <th class="px-4 py-2 font-medium">对象</th>
                                <th class="px-4 py-2 font-medium">触发</th>
                                <th class="px-4 py-2 font-medium">处理</th>
                            </tr>
                        </thead>
                        <tbody class="divide-y divide-line">
                            <tr v-for="event in events" :key="event.id" class="bg-white">
                                <td class="whitespace-nowrap px-4 py-2 text-ink-soft">{{ fmtTime(event.occurred_at) }}</td>
                                <td class="px-4 py-2 text-ink">
                                    {{ EVENT_LABEL[event.type] || event.type }}
                                    <span class="ml-1 font-mono text-[10px] text-ink-faint">{{ event.type }}</span>
                                </td>
                                <td class="px-4 py-2 text-ink-soft">
                                    {{ event.aggregate_type }} · {{ event.aggregate_id.slice(0, 8) }}
                                </td>
                                <td class="px-4 py-2 text-ink-soft">{{ event.actor_type }}</td>
                                <td class="px-4 py-2">
                                    <span v-if="event.processed_at" class="text-emerald-700">已处理</span>
                                    <span v-else class="text-amber-700">待处理{{ event.attempts ? `（${event.attempts} 次）` : "" }}</span>
                                </td>
                            </tr>
                            <tr v-if="!events.length">
                                <td colspan="5" class="px-4 py-10 text-center text-[12px] text-ink-faint">还没有事件。</td>
                            </tr>
                        </tbody>
                    </table>
                </div>
            </div>

            <!-- 提议 -->
            <div v-else-if="tab === 'decisions'" class="mt-4">
                <p class="text-[11px] text-ink-faint">
                    批准后会开启阶段并按 playbook 生成任务，由后台 worker 执行；执行结果在这里更新，项目页可看到新任务。
                </p>
                <div class="mt-2 shell-card overflow-x-auto">
                    <table class="w-full min-w-[980px] text-[12px]">
                        <thead class="border-b border-line bg-white text-left text-[10.5px] tracking-[0.06em] text-ink-faint uppercase">
                            <tr>
                                <th class="px-4 py-2 font-medium">时间</th>
                                <th class="px-4 py-2 font-medium">提议</th>
                                <th class="px-4 py-2 font-medium">项目</th>
                                <th class="px-4 py-2 font-medium">智能体</th>
                                <th class="px-4 py-2 font-medium">风险</th>
                                <th class="px-4 py-2 font-medium">状态</th>
                                <th class="px-4 py-2 font-medium">操作</th>
                            </tr>
                        </thead>
                        <tbody class="divide-y divide-line">
                            <tr v-for="item in decisions" :key="item.id" class="bg-white">
                                <td class="whitespace-nowrap px-4 py-2 text-ink-soft">{{ fmtTime(item.proposed_at) }}</td>
                                <td class="px-4 py-2">
                                    <p class="text-ink">{{ item.title }}</p>
                                    <p class="mt-0.5 text-[11px] text-ink-faint">{{ item.reason }}</p>
                                    <ul v-if="draftTasks(item).length" class="mt-1 flex flex-wrap gap-1.5">
                                        <li
                                            v-for="task in draftTasks(item)"
                                            :key="task.name"
                                            class="border border-line bg-paper px-1.5 py-0.5 text-[10.5px] text-ink-soft"
                                        >
                                            {{ task.name }}<template v-if="task.estimate_hours"> · {{ task.estimate_hours }}h</template>
                                        </li>
                                    </ul>
                                </td>
                                <td class="px-4 py-2 text-ink-soft">{{ item.project_name || "—" }}</td>
                                <td class="px-4 py-2 text-ink-soft">{{ item.agent_name }}</td>
                                <td class="px-4 py-2">
                                    <span class="border px-1.5 py-0.5 text-[10.5px]" :class="riskTone(item.risk_level)">{{ item.risk_level }}</span>
                                </td>
                                <td class="px-4 py-2">
                                    <span class="border px-1.5 py-0.5 text-[10.5px]" :class="statusTone(item.status)">{{ item.status }}</span>
                                    <span v-if="item.status === '已批准' && !item.executed_at" class="ml-1 text-[10px] text-ink-faint">执行中…</span>
                                </td>
                                <td class="px-4 py-2">
                                    <div v-if="item.status === '提议'" class="flex gap-1.5">
                                        <button class="btn-quiet !px-2 !py-0.5 text-[11px]" type="button" :disabled="acting === item.id" @click="decide(item, '已批准')">
                                            批准并执行
                                        </button>
                                        <button class="btn-quiet !px-2 !py-0.5 text-[11px] !text-accent" type="button" :disabled="acting === item.id" @click="decide(item, '已拒绝')">
                                            拒绝
                                        </button>
                                    </div>
                                    <span v-else-if="item.status === '失败'" class="text-[11px] text-accent">{{ item.error || "执行失败" }}</span>
                                    <span v-else class="text-ink-faint">—</span>
                                </td>
                            </tr>
                            <tr v-if="!decisions.length">
                                <td colspan="7" class="px-4 py-10 text-center text-[12px] text-ink-faint">还没有提议。</td>
                            </tr>
                        </tbody>
                    </table>
                </div>
            </div>

            <!-- 知识 -->
            <div v-else-if="tab === 'knowledge'" class="mt-4">
                <div class="shell-card px-4 py-3">
                    <div class="flex flex-wrap items-end gap-4">
                        <label class="flex flex-col gap-1">
                            <span class="text-[10px] tracking-[0.08em] text-ink-faint uppercase">项目</span>
                            <select v-model="selectedProject" class="field !w-[220px] !py-1.5 !text-[12.5px]" @change="loadKnowledge">
                                <option v-for="p in projects" :key="p.id" :value="p.id">{{ p.name }}</option>
                            </select>
                        </label>
                        <label class="flex min-w-[200px] flex-1 flex-col gap-1">
                            <span class="text-[10px] tracking-[0.08em] text-ink-faint uppercase">检索</span>
                            <input
                                v-model="knowledgeQuery"
                                class="field !py-1.5 !text-[12.5px]"
                                placeholder="输入关键词，如：需求 / 风险 / 进度"
                                @keyup.enter="loadKnowledge"
                            />
                        </label>
                        <button class="btn-solid !py-1.5 text-[12px]" type="button" :disabled="knowledgeLoading" @click="loadKnowledge">
                            {{ knowledgeLoading ? "检索中…" : "检索" }}
                        </button>
                        <span class="ml-auto text-[11px] text-ink-faint">资料 {{ knowledgeDocs.length }} 份</span>
                    </div>
                </div>
                <div class="mt-3 grid gap-3 lg:grid-cols-[0.9fr_1.1fr]">
                    <div class="shell-card">
                        <header class="flex items-center justify-between border-b border-line px-4 py-2.5">
                            <h3 class="font-display text-[14px] text-ink">项目资料</h3>
                            <span class="text-[10.5px] text-ink-faint">自动索引</span>
                        </header>
                        <ul class="divide-y divide-line">
                            <li v-for="doc in knowledgeDocs" :key="doc.id" class="px-4 py-2.5 text-[12px]">
                                <p class="text-ink">{{ doc.title }}</p>
                                <p class="mt-0.5 text-[10.5px] text-ink-faint">
                                    {{ sourceLabel(doc.source_type) }} · {{ doc.chunks }} 段 · {{ fmtTime(doc.updated_at) }}
                                </p>
                            </li>
                            <li v-if="!knowledgeDocs.length" class="px-4 py-8 text-center text-[12px] text-ink-faint">
                                还没有资料；上传策划书或完成任务后会自动索引。
                            </li>
                        </ul>
                    </div>
                    <div class="shell-card">
                        <header class="flex items-center justify-between border-b border-line px-4 py-2.5">
                            <h3 class="font-display text-[14px] text-ink">检索结果</h3>
                            <span class="text-[10.5px] text-ink-faint">带引用片段</span>
                        </header>
                        <ul class="divide-y divide-line">
                            <li v-for="hit in knowledgeHits" :key="hit.doc_id + hit.content" class="px-4 py-2.5 text-[12px]">
                                <div class="flex flex-wrap items-center gap-2">
                                    <span class="border border-line bg-paper px-1.5 py-0.5 font-mono text-[10.5px]">[{{ hit.ref }}]</span>
                                    <span class="text-ink">{{ hit.title }}</span>
                                    <span class="text-[10.5px] text-ink-faint">{{ sourceLabel(hit.source_type) }}</span>
                                    <span class="ml-auto text-[10.5px] text-ink-faint">score {{ fmtScore(hit.score) }}</span>
                                </div>
                                <p class="mt-1 text-[11.5px] leading-relaxed text-ink-soft">{{ hit.content }}</p>
                            </li>
                            <li v-if="!knowledgeHits.length" class="px-4 py-8 text-center text-[12px] text-ink-faint">
                                {{ knowledgeQuery ? "没有命中，换个关键词试试。" : "输入关键词检索项目资料。" }}
                            </li>
                        </ul>
                    </div>
                </div>
            </div>

            <!-- 评测 -->
            <div v-else-if="tab === 'eval'" class="mt-4">
                <p class="text-[11px] text-ink-faint">生产经营指标来自复核、平台执行、门禁、提议和任务；回归用例按固定输入验证执行者与复核者，单独统计。</p>
                <div class="mt-2 grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
                    <div class="shell-card px-4 py-3">
                        <p class="text-[11px] text-ink-faint">复核通过率</p>
                        <p class="mt-1 font-display text-[24px] leading-none text-ink">{{ evalSummary?.review_pass_rate ?? 0 }}%</p>
                        <p class="mt-1 text-[10.5px] text-ink-faint">{{ evalSummary?.review_passed ?? 0 }} / {{ evalSummary?.review_total ?? 0 }} 次复核</p>
                    </div>
                    <div class="shell-card px-4 py-3">
                        <p class="text-[11px] text-ink-faint">执行成功率</p>
                        <p class="mt-1 font-display text-[24px] leading-none text-ink">{{ evalSummary?.run_success_rate ?? 0 }}%</p>
                        <p class="mt-1 text-[10.5px] text-ink-faint">{{ evalSummary?.run_success ?? 0 }} / {{ evalSummary?.run_total ?? 0 }} 次执行</p>
                    </div>
                    <div class="shell-card px-4 py-3">
                        <p class="text-[11px] text-ink-faint">门禁通过率</p>
                        <p class="mt-1 font-display text-[24px] leading-none text-ink">{{ evalSummary?.gate_pass_rate ?? 0 }}%</p>
                        <p class="mt-1 text-[10.5px] text-ink-faint">{{ evalSummary?.gate_passed ?? 0 }} / {{ evalSummary?.gate_total ?? 0 }} 次评估</p>
                    </div>
                    <div class="shell-card px-4 py-3">
                        <p class="text-[11px] text-ink-faint">按期完成率</p>
                        <p class="mt-1 font-display text-[24px] leading-none text-ink">{{ evalSummary?.task_on_time_rate ?? 0 }}%</p>
                        <p class="mt-1 text-[10.5px] text-ink-faint">{{ evalSummary?.task_on_time ?? 0 }} / {{ evalSummary?.task_done ?? 0 }} 个已完成任务</p>
                    </div>
                    <div class="shell-card px-4 py-3">
                        <p class="text-[11px] text-ink-faint">复核返工率</p>
                        <p class="mt-1 font-display text-[24px] leading-none" :class="(evalSummary?.review_rework_rate ?? 0) > 0 ? 'text-amber-700' : 'text-ink'">
                            {{ evalSummary?.review_rework_rate ?? 0 }}%
                        </p>
                        <p class="mt-1 text-[10.5px] text-ink-faint">{{ evalSummary?.review_rework ?? 0 }} 次返工</p>
                    </div>
                    <div class="shell-card px-4 py-3">
                        <p class="text-[11px] text-ink-faint">自动批准占比</p>
                        <p class="mt-1 font-display text-[24px] leading-none text-ink">{{ evalSummary?.auto_decision_rate ?? 0 }}%</p>
                        <p class="mt-1 text-[10.5px] text-ink-faint">{{ evalSummary?.decision_auto ?? 0 }} / {{ evalSummary?.decision_total ?? 0 }} 次已执行</p>
                    </div>
                    <div class="shell-card px-4 py-3">
                        <p class="text-[11px] text-ink-faint">模型 token</p>
                        <p class="mt-1 font-display text-[24px] leading-none text-ink">{{ (evalSummary?.tokens ?? 0).toLocaleString() }}</p>
                        <p class="mt-1 text-[10.5px] text-ink-faint">执行 + 评测</p>
                    </div>
                    <div class="shell-card px-4 py-3">
                        <p class="text-[11px] text-ink-faint">模型费用</p>
                        <p class="mt-1 font-display text-[24px] leading-none text-ink">${{ (evalSummary?.cost_usd ?? 0).toFixed(4) }}</p>
                        <p class="mt-1 text-[10.5px] text-ink-faint">执行 + 评测累计</p>
                    </div>
                    <div class="shell-card px-4 py-3">
                        <p class="text-[11px] text-ink-faint">回归用例通过率</p>
                        <p class="mt-1 font-display text-[24px] leading-none text-ink">{{ evalSummary?.eval_pass_rate ?? 0 }}%</p>
                        <p class="mt-1 text-[10.5px] text-ink-faint">{{ evalSummary?.eval_passed ?? 0 }} / {{ evalSummary?.eval_total ?? 0 }} 次执行</p>
                    </div>
                </div>

                <div class="mt-5 flex flex-wrap items-center gap-2">
                    <h3 class="font-display text-[15px] text-ink">回归用例</h3>
                    <span class="text-[11px] text-ink-faint">固定输入 + 预期；改模型、提示词、技能前先跑一遍</span>
                    <div class="ml-auto flex items-center gap-2">
                        <button class="btn-quiet !py-1.5 text-[12px]" type="button" @click="loadEval">刷新</button>
                        <button class="btn-quiet !py-1.5 text-[12px]" type="button" @click="showCaseForm = !showCaseForm">
                            {{ showCaseForm ? "收起" : "新增用例" }}
                        </button>
                        <button class="btn-solid !py-1.5 text-[12px]" type="button" :disabled="evalLoading" @click="runAllCases">
                            全部运行
                        </button>
                    </div>
                </div>

                <div v-if="showCaseForm" class="mt-2 shell-card px-4 py-3">
                    <div class="grid gap-3 sm:grid-cols-2">
                        <label class="flex flex-col gap-1">
                            <span class="text-[10px] tracking-[0.08em] text-ink-faint uppercase">名称</span>
                            <input v-model="newCase.name" class="field !py-1.5 !text-[12.5px]" placeholder="例如：周报 · 大额合同项目" />
                        </label>
                        <label class="flex flex-col gap-1">
                            <span class="text-[10px] tracking-[0.08em] text-ink-faint uppercase">类型</span>
                            <select v-model="newCase.kind" class="field !py-1.5 !text-[12.5px]">
                                <option value="weekly_report">周报生成</option>
                                <option value="review">复核判断</option>
                            </select>
                        </label>
                        <label class="flex flex-col gap-1 sm:col-span-2">
                            <span class="text-[10px] tracking-[0.08em] text-ink-faint uppercase">说明</span>
                            <input v-model="newCase.description" class="field !py-1.5 !text-[12.5px]" placeholder="这条用例验证什么" />
                        </label>
                        <label class="flex flex-col gap-1 sm:col-span-2">
                            <span class="text-[10px] tracking-[0.08em] text-ink-faint uppercase">输入 JSON</span>
                            <textarea
                                v-model="newCase.input"
                                class="field font-mono !text-[11px]"
                                rows="6"
                                placeholder='{"context":"## 项目\n...","knowledge":[{"ref":"K1","title":"...","content":"..."}]}'
                            ></textarea>
                        </label>
                        <label class="flex flex-col gap-1 sm:col-span-2">
                            <span class="text-[10px] tracking-[0.08em] text-ink-faint uppercase">预期 JSON</span>
                            <textarea
                                v-model="newCase.expectations"
                                class="field font-mono !text-[11px]"
                                rows="4"
                                placeholder='{"required_sections":["本周概览"],"must_cite":true,"min_chars":600}'
                            ></textarea>
                        </label>
                    </div>
                    <div class="mt-3 flex justify-end gap-2">
                        <button class="btn-quiet !py-1.5 text-[12px]" type="button" @click="showCaseForm = false">取消</button>
                        <button class="btn-solid !py-1.5 text-[12px]" type="button" :disabled="caseSaving" @click="saveCase">
                            {{ caseSaving ? "保存中…" : "保存用例" }}
                        </button>
                    </div>
                </div>

                <div class="mt-2 shell-card overflow-x-auto">
                    <table class="w-full min-w-[860px] text-[12px]">
                        <thead class="border-b border-line bg-white text-left text-[10.5px] tracking-[0.06em] text-ink-faint uppercase">
                            <tr>
                                <th class="px-4 py-2 font-medium">用例</th>
                                <th class="px-4 py-2 font-medium">类型</th>
                                <th class="px-4 py-2 font-medium">最近结果</th>
                                <th class="px-4 py-2 font-medium">分数</th>
                                <th class="px-4 py-2 font-medium">时间</th>
                                <th class="px-4 py-2 font-medium">操作</th>
                            </tr>
                        </thead>
                        <tbody class="divide-y divide-line">
                            <tr v-for="item in evalCases" :key="item.id" :class="item.enabled ? '' : 'opacity-50'">
                                <td class="px-4 py-2.5">
                                    <p class="text-ink">{{ item.name }}</p>
                                    <p class="mt-0.5 text-[10.5px] text-ink-faint">{{ item.description || "—" }}</p>
                                </td>
                                <td class="px-4 py-2.5 text-ink-soft">{{ caseKindLabel(item.kind) }}</td>
                                <td class="px-4 py-2.5">
                                    <span v-if="item.last_status" class="border px-1.5 py-0.5 text-[10.5px]" :class="statusTone(item.last_status)">
                                        {{ item.last_status }}
                                    </span>
                                    <span v-else class="text-ink-faint">未执行</span>
                                </td>
                                <td class="px-4 py-2.5">{{ item.last_status ? item.last_score : "—" }}</td>
                                <td class="px-4 py-2.5 text-[10.5px] text-ink-faint">{{ fmtTime(item.last_run_at) }}</td>
                                <td class="px-4 py-2.5">
                                    <div class="flex items-center gap-1">
                                        <button
                                            class="btn-quiet !px-2 !py-0.5 text-[11px]"
                                            type="button"
                                            :disabled="runningCase === item.id || !item.enabled"
                                            @click="runCase(item)"
                                        >
                                            运行
                                        </button>
                                        <button class="btn-quiet !px-2 !py-0.5 text-[11px]" type="button" @click="toggleCase(item)">
                                            {{ item.enabled ? "停用" : "启用" }}
                                        </button>
                                        <button
                                            class="btn-quiet !px-2 !py-0.5 text-[11px] !text-accent"
                                            type="button"
                                            @click="removeCase(item)"
                                        >
                                            删除
                                        </button>
                                    </div>
                                </td>
                            </tr>
                            <tr v-if="!evalCases.length">
                                <td colspan="6" class="px-4 py-8 text-center text-[12px] text-ink-faint">
                                    还没有用例；点「新增用例」或直接调用接口创建。
                                </td>
                            </tr>
                        </tbody>
                    </table>
                </div>

                <div class="mt-3 shell-card">
                    <header class="flex items-center justify-between border-b border-line px-4 py-2.5">
                        <h3 class="font-display text-[14px] text-ink">最近执行</h3>
                        <span class="text-[10.5px] text-ink-faint">
                            {{ evalLoading ? "正在读取…" : `${evalRuns.length} 次` }}
                        </span>
                    </header>
                    <ul class="divide-y divide-line">
                        <li v-for="run in evalRuns" :key="run.id" class="px-4 py-2.5 text-[12px]">
                            <div class="flex flex-wrap items-center gap-2">
                                <span class="border px-1.5 py-0.5 text-[10.5px]" :class="statusTone(run.status)">{{ run.status }}</span>
                                <span class="text-ink">{{ run.case_name }}</span>
                                <span class="text-[10.5px] text-ink-faint">
                                    {{ run.score }} 分 · {{ run.prompt_tokens + run.completion_tokens }} tokens · ${{ run.cost_usd.toFixed(4) }}
                                </span>
                                <span class="ml-auto text-[10.5px] text-ink-faint">{{ fmtTime(run.finished_at || run.created_at) }}</span>
                            </div>
                            <p v-if="run.detail" class="mt-1 text-[11px] text-ink-soft">{{ run.detail }}</p>
                            <details v-if="run.checks?.length" class="mt-1">
                                <summary class="cursor-pointer text-[10.5px] text-ink-faint">查看检查项与产出</summary>
                                <ul class="mt-1 space-y-0.5">
                                    <li
                                        v-for="check in run.checks"
                                        :key="check.name"
                                        class="text-[11px]"
                                        :class="check.passed ? 'text-ink-soft' : 'text-accent'"
                                    >
                                        {{ check.passed ? "✓" : "✗" }} {{ check.name
                                        }}<span v-if="!check.passed && check.detail">：{{ check.detail }}</span>
                                    </li>
                                </ul>
                                <pre class="mt-2 max-h-[260px] overflow-auto whitespace-pre-wrap border border-line bg-paper p-2 text-[10.5px] leading-relaxed text-ink-soft">{{ run.output }}</pre>
                            </details>
                        </li>
                        <li v-if="!evalRuns.length" class="px-4 py-8 text-center text-[12px] text-ink-faint">
                            还没有执行记录；点用例右侧「运行」。
                        </li>
                    </ul>
                </div>
            </div>
        </template>
    </section>
</template>
