<script setup lang="ts">
/** 智能体中心：身份、流程定义、领域事件、提议与决策。 */
import { computed, onMounted, reactive, ref } from "vue";

import {
    createEvalCase,
    deleteEvalCase,
    getAutonomy,
    getEvalSummary,
    getInsights,
    getKnowledge,
    listAgents,
    listDomainEvents,
    listLedger,
    listEvalCases,
    listEvalRuns,
    listPlaybooks,
    rollbackAutonomyAction,
    runEvalCase,
    saveAutonomyGlobal,
    setAgentStatus,
    setEvalCaseEnabled,
    setProjectAutonomy,
    updateAgent,
    updatePlaybookStage,
    type AgentItem,
    type AutonomyOverview,
    type DomainEvent,
    type EvalCase,
    type EvalRun,
    type EvalSummary,
    type EventSummary,
    type Insights,
    type KnowledgeDoc,
    type KnowledgeHit,
    type LedgerItem,
    type PlaybookItem,
    type PlaybookStage,
} from "@/@api/agents";
import { listProjects, type Project } from "@/@api/projects";
import LedgerList, { type LedgerRowView } from "@/components/ledger/LedgerList.vue";
import { useToast } from "@/composables/useToast";

const toast = useToast();

type TabKey =
    | "agents"
    | "playbooks"
    | "ledger"
    | "events"
    | "knowledge"
    | "eval"
    | "autonomy";
const TABS: { key: TabKey; label: string }[] = [
    { key: "agents", label: "智能体" },
    { key: "playbooks", label: "流程" },
    { key: "ledger", label: "台账" },
    { key: "knowledge", label: "知识" },
    { key: "eval", label: "评测" },
    { key: "autonomy", label: "自治" },
    { key: "events", label: "日志" },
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
const autonomy = ref<AutonomyOverview | null>(null);
const autonomyLoading = ref(false);
const autonomySaving = ref(false);
const globalEnabled = ref(false);
const actionToggles = ref<Record<string, boolean>>({});
const rollingBack = ref("");
const insights = ref<Insights | null>(null);
const agentFormOpen = ref(false);
const agentSaving = ref(false);
const agentForm = reactive({ id: "", name: "", model_name: "", concurrency: 1 });

function openAgentForm(item: AgentItem): void {
    agentForm.id = item.id;
    agentForm.name = item.name;
    agentForm.model_name = item.model_name;
    agentForm.concurrency = item.concurrency || 1;
    agentFormOpen.value = true;
}

async function saveAgentForm(): Promise<void> {
    const name = agentForm.name.trim();
    const modelName = agentForm.model_name.trim();
    if (!name || !modelName) {
        toast.error("名称和模型名必填");
        return;
    }
    agentSaving.value = true;
    try {
        await updateAgent(agentForm.id, {
            name,
            model_name: modelName,
            concurrency: Number(agentForm.concurrency) || 1,
        });
        toast.success("智能体已保存，换模型对下一次认领生效");
        agentFormOpen.value = false;
        await load();
    } catch (err) {
        toast.error(err instanceof Error ? err.message : "保存失败");
    } finally {
        agentSaving.value = false;
    }
}
const autonomyLabels = computed(() =>
    [...(autonomy.value?.action_labels ?? [])].sort((a, b) => a.key.localeCompare(b.key)),
);

const AUTONOMY_ACTION_LABEL: Record<string, string> = {
    "task.mark_delayed": "标记逾期",
    "task.auto_assign": "自动派单",
    "task.auto_split": "自动拆任务",
    "template.calibrate_estimate": "校准估算",
    "stage.skip": "跳过阶段",
};

const agents = ref<AgentItem[]>([]);
const playbooks = ref<PlaybookItem[]>([]);
const events = ref<DomainEvent[]>([]);
const eventSummary = ref<EventSummary>({ total: 0, pending: 0, today: 0 });
const ledgerItems = ref<LedgerItem[]>([]);
const ledgerLoading = ref(false);
const ledgerProject = ref("");
const ledgerKind = ref("");

/** 流程按项目类型聚合：只展示当前发布版本。 */
const playbookCards = computed(() => {
    const byType = new Map<string, PlaybookItem[]>();
    for (const book of playbooks.value) {
        const list = byType.get(book.project_type) ?? [];
        list.push(book);
        byType.set(book.project_type, list);
    }
    return [...byType.entries()].map(([type, list]) => {
        const published = list.filter((b) => b.status === "已发布").sort((a, b) => b.version - a.version);
        return {
            projectType: type,
            current: published[0] ?? list.sort((a, b) => b.version - a.version)[0],
            versions: list.length,
        };
    });
});

/** 保存阶段的「阻塞后续阶段 / 启动时机」配置（后端只动这两个字段）。 */
async function saveStageConfig(book: PlaybookItem, stage: PlaybookStage): Promise<void> {
    try {
        const res = await updatePlaybookStage(book.id, stage.key, {
            blocking: stage.blocking !== false,
            start_after: stage.start_after || "",
        });
        stage.blocking = res.blocking;
        stage.start_after = res.start_after || "";
        toast.success(`「${stage.name}」阶段配置已保存`);
    } catch (err) {
        toast.error(err instanceof Error ? err.message : "保存阶段配置失败");
    }
}

function toggleStageBlocking(book: PlaybookItem, stage: PlaybookStage, ev: Event): void {
    stage.blocking = (ev.target as HTMLInputElement).checked;
    void saveStageConfig(book, stage);
}

function changeStageStartAfter(book: PlaybookItem, stage: PlaybookStage, ev: Event): void {
    stage.start_after = (ev.target as HTMLSelectElement).value;
    void saveStageConfig(book, stage);
}

const visibleLedger = computed(() =>
    ledgerKind.value ? ledgerItems.value.filter((row) => row.kind === ledgerKind.value) : ledgerItems.value,
);

function ledgerKindLabel(kind: string): string {
    switch (kind) {
        case "decision":
            return "提议";
        case "gate":
            return "门禁";
        case "review":
            return "复核";
        case "run":
            return "执行";
        case "task":
            return "任务动作";
        default:
            return kind;
    }
}

const ledgerRows = computed<LedgerRowView[]>(() =>
    visibleLedger.value.map((row) => ({
        key: `${row.kind}-${row.id}`,
        badge: ledgerKindLabel(row.kind),
        title: row.title,
        project: row.project_name,
        detail: row.detail,
        actor: row.actor,
        at: fmtTime(row.at),
    })),
);

async function loadLedger(): Promise<void> {
    ledgerLoading.value = true;
    try {
        const data = await listLedger(ledgerProject.value);
        ledgerItems.value = data.items;
    } catch (err) {
        toast.error(err instanceof Error ? err.message : "读取台账失败");
    } finally {
        ledgerLoading.value = false;
    }
}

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
    "autonomy.setting_changed": "自治设置",
    "autonomy.project_changed": "项目自治开关",
    "autonomy.task_delayed": "自动标记逾期",
    "autonomy.task_assigned": "自动派单",
    "autonomy.task_split": "自动拆任务",
    "autonomy.estimate_calibrated": "校准估算",
    "stage.skipped": "阶段跳过",
    "stage.optional_review": "可选阶段待确认",
    "task.plan_waiting_approval": "策划待审批",
    "task.plan_published": "策划已归档",
    "task.archive_failed": "归档失败",
    "task.archive_retry_requested": "重试归档",
    "agent.config_updated": "修改智能体配置",
    "agent.executor_created": "新增执行者",
    "task.execution_retry_requested": "重新执行",
    "autonomy.rolled_back": "自动动作回滚",
};


async function load(): Promise<void> {
    loading.value = true;
    error.value = "";
    try {
        const [a, p, e, pr] = await Promise.all([
            listAgents(),
            listPlaybooks(),
            listDomainEvents(),
            listProjects(),
        ]);
        agents.value = a.items;
        playbooks.value = p.items;
        events.value = e.items;
        eventSummary.value = e.summary;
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
    if (key === "ledger") await loadLedger();
    if (key === "autonomy") await loadAutonomy();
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
        const [summary, cases, runs, insightData] = await Promise.all([
            getEvalSummary(),
            listEvalCases(),
            listEvalRuns("", 20),
            getInsights(),
        ]);
        evalSummary.value = summary;
        evalCases.value = cases.items;
        evalRuns.value = runs.items;
        insights.value = insightData;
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

async function loadAutonomy(): Promise<void> {
    autonomyLoading.value = true;
    try {
        const data = await getAutonomy();
        autonomy.value = data;
        globalEnabled.value = data.global.enabled;
        actionToggles.value = { ...data.global.actions };
    } catch (err) {
        toast.error(err instanceof Error ? err.message : "读取自治设置失败");
    } finally {
        autonomyLoading.value = false;
    }
}

async function saveGlobalAutonomy(): Promise<void> {
    autonomySaving.value = true;
    try {
        await saveAutonomyGlobal({ enabled: globalEnabled.value, actions: actionToggles.value });
        toast.success("自治设置已保存");
        await loadAutonomy();
    } catch (err) {
        toast.error(err instanceof Error ? err.message : "保存失败");
    } finally {
        autonomySaving.value = false;
    }
}

async function toggleProjectAutonomy(id: string, enabled: boolean): Promise<void> {
    try {
        await setProjectAutonomy(id, !enabled);
        toast.success(enabled ? "项目自治已关闭" : "项目自治已开启");
        await loadAutonomy();
    } catch (err) {
        toast.error(err instanceof Error ? err.message : "操作失败");
    }
}

async function rollbackAction(id: string): Promise<void> {
    if (!window.confirm("回滚这次自动动作？")) return;
    rollingBack.value = id;
    try {
        const result = await rollbackAutonomyAction(id);
        toast.success(result.note || "已回滚");
        await loadAutonomy();
    } catch (err) {
        toast.error(err instanceof Error ? err.message : "回滚失败");
    } finally {
        rollingBack.value = "";
    }
}

function fmtRatio(value: number): string {
    return value > 0 ? `${value.toFixed(2)}x` : "—";
}

function ratioTone(ratio: number): string {
    if (ratio > 1.3) return "text-danger";
    if (ratio > 0 && ratio < 0.7) return "text-amber-700";
    return "text-ink";
}

function autonomyActionLabel(action: string): string {
    return AUTONOMY_ACTION_LABEL[action] ?? action;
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
        return "border-danger/40 bg-danger-soft text-danger";
    }
    if (status === "提议" || status === "待执行" || status === "执行中") return "border-amber-500/40 bg-amber-50 text-amber-700";
    return "border-line bg-paper text-ink-faint";
}

function riskTone(level: string): string {
    if (level === "L1" || level === "L0") return "border-emerald-600/30 bg-emerald-50 text-emerald-700";
    if (level === "L2") return "border-amber-500/40 bg-amber-50 text-amber-700";
    return "border-danger/40 bg-danger-soft text-danger";
}

function policyNumber(book: PlaybookItem, key: string): string {
    const value = book.gate_policy?.[key];
    return typeof value === "number" ? `${value}` : "—";
}

function policyStages(book: PlaybookItem, key: string): string {
    const value = book.gate_policy?.[key];
    return Array.isArray(value) && value.length ? value.join("、") : "无";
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
            </button>
        </div>

        <p v-if="error" class="rounded-md mt-3 border border-danger/30 bg-danger-soft/60 px-4 py-2 text-[12px] text-danger">
            {{ error }}
        </p>

        <div v-if="loading" class="rounded-lg mt-4 border border-line bg-white px-5 py-16 text-center text-[12.5px] text-ink-faint">
            正在加载…
        </div>

        <template v-else>
            <!-- 智能体 -->
            <div v-if="tab === 'agents'" class="mt-4 shell-card">
                <div class="overflow-x-auto">
                    <table class="w-full min-w-[860px] text-[12px]">
                        <thead class="border-b border-line bg-[#f8fbfe] text-left text-[10.5px] tracking-[0.06em] text-ink-faint uppercase">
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
                                    <span v-for="cap in agent.capabilities" :key="cap" class="rounded mr-1 inline-block border border-line bg-paper px-1.5 py-0.5 font-mono text-[10.5px]">
                                        {{ cap }}
                                    </span>
                                </td>
                                <td class="px-4 py-2.5 font-mono text-[11px] text-ink-soft">
                                    {{ agent.model_provider }} / {{ agent.model_name }}
                                </td>
                                <td class="px-4 py-2.5 text-ink-soft">{{ agent.concurrency }}</td>
                                <td class="px-4 py-2.5">
                                    <span class="rounded border px-1.5 py-0.5 text-[10.5px]" :class="statusTone(agent.status)">{{ agent.status }}</span>
                                </td>
                                <td class="px-4 py-2.5">
                                    <div class="flex gap-1">
                                        <button class="btn-quiet !px-2 !py-0.5 text-[11px]" type="button" @click="openAgentForm(agent)">
                                            配置
                                        </button>
                                        <button
                                            class="btn-quiet !px-2 !py-0.5 text-[11px]"
                                            type="button"
                                            :disabled="acting === agent.id"
                                            @click="toggleAgent(agent)"
                                        >
                                            {{ agent.status === "启用" ? "停用" : "启用" }}
                                        </button>
                                    </div>
                                </td>
                            </tr>
                        </tbody>
                    </table>
                </div>
            </div>

            <!-- 流程 -->
            <div v-else-if="tab === 'playbooks'" class="mt-4">
                <p class="text-[11px] text-ink-faint">
                    流程内容随平台版本发布（系统内置），页面只读；同一项目类型只展示当前发布版本。
                </p>
                <div class="mt-2 grid gap-3 lg:grid-cols-2">
                    <article v-for="card in playbookCards" :key="card.projectType" class="shell-card px-5 py-4">
                        <header class="flex flex-wrap items-center justify-between gap-2">
                            <div class="flex items-center gap-2">
                                <h3 class="font-display text-[15px] text-ink">{{ card.projectType }}</h3>
                                <span class="rounded border border-line bg-paper px-1.5 py-0.5 text-[10.5px] text-ink-soft">v{{ card.current.version }}</span>
                                <span class="rounded border px-1.5 py-0.5 text-[10.5px]" :class="statusTone(card.current.status)">{{ card.current.status }}</span>
                            </div>
                            <span class="text-[10.5px] text-ink-faint">
                                {{ card.current.stages.length }} 个阶段 · {{ card.versions }} 个版本
                            </span>
                        </header>
                        <div class="mt-3 space-y-1">
                            <details v-for="stage in card.current.stages" :key="stage.key" class="border border-line bg-white">
                                <summary class="flex cursor-pointer select-none items-center gap-2 px-2 py-1 text-[11.5px] text-ink-soft">
                                    <span>{{ stage.name }}</span>
                                    <span v-if="stage.blocking === false" class="rounded border border-accent/40 bg-accent/5 px-1 py-0.5 text-[9.5px] leading-none text-accent">并行</span>
                                    <span class="text-[10px] text-ink-faint">{{ stage.tasks?.length ?? 0 }} 个任务</span>
                                </summary>
                                <div class="flex flex-wrap items-center gap-x-4 gap-y-1 border-t border-line bg-paper px-2 py-1.5 text-[11px]">
                                    <label class="flex cursor-pointer items-center gap-1.5">
                                        <input type="checkbox" class="h-3.5 w-3.5 accent-ink" :checked="stage.blocking !== false" @change="toggleStageBlocking(card.current, stage, $event)" />
                                        <span class="text-ink-soft">阻塞后续阶段</span>
                                    </label>
                                    <label v-if="stage.blocking === false" class="flex items-center gap-1.5 text-ink-soft">
                                        启动时机
                                        <select class="field !py-0.5 !text-[11px]" :value="stage.start_after || ''" @change="changeStageStartAfter(card.current, stage, $event)">
                                            <option value="">默认（前一阶段完成）</option>
                                            <option v-for="s in card.current.stages.filter((x) => x.key !== stage.key)" :key="s.key" :value="s.key">{{ s.name }}</option>
                                        </select>
                                    </label>
                                    <span v-else class="text-[10px] text-ink-faint">串行：必须完成后才能进入下一阶段</span>
                                </div>
                                <ul v-if="stage.tasks?.length" class="divide-y divide-line border-t border-line">
                                    <li v-for="task in stage.tasks" :key="task.code" class="flex items-center justify-between px-2 py-1 text-[11px]">
                                        <span class="text-ink-soft">{{ task.name }}</span>
                                        <span class="font-mono text-[10px] text-ink-faint">{{ task.code }} · {{ task.estimate_hours }}h</span>
                                    </li>
                                </ul>
                                <p v-else class="border-t border-line px-2 py-1 text-[10.5px] text-ink-faint">该阶段未配置任务模板</p>
                            </details>
                        </div>
                        <dl class="mt-3 divide-y divide-line border-t border-line text-[11.5px]">
                            <div class="flex justify-between py-1.5">
                                <dt class="text-ink-faint">L1 自动（金额上限）</dt>
                                <dd class="text-ink-soft">{{ policyNumber(card.current, "l1_max_amount") }} 万</dd>
                            </div>
                            <div class="flex justify-between py-1.5">
                                <dt class="text-ink-faint">L2 项目经理（金额上限）</dt>
                                <dd class="text-ink-soft">{{ policyNumber(card.current, "l2_max_amount") }} 万</dd>
                            </div>
                            <div class="flex justify-between py-1.5">
                                <dt class="text-ink-faint">关键阶段</dt>
                                <dd class="text-ink-soft">{{ policyStages(card.current, "critical_stages") }}</dd>
                            </div>
                            <div class="flex justify-between py-1.5">
                                <dt class="text-ink-faint">中等阶段</dt>
                                <dd class="text-ink-soft">{{ policyStages(card.current, "medium_stages") }}</dd>
                            </div>
                        </dl>
                    </article>
                    <p v-if="!playbookCards.length" class="text-[12px] text-ink-faint">还没有流程定义。</p>
                </div>
            </div>
            <!-- 日志 -->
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
                        <thead class="border-b border-line bg-[#f8fbfe] text-left text-[10.5px] tracking-[0.06em] text-ink-faint uppercase">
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

            <!-- 台账 -->
            <div v-else-if="tab === 'ledger'" class="mt-4">
                <div class="flex flex-wrap items-center gap-2">
                    <p class="text-[11px] text-ink-faint">
                        按项目汇总的只读时间线：提议、门禁、复核、执行和任务处理动作。
                    </p>
                    <select v-model="ledgerProject" class="field ml-auto !w-auto !py-1.5 !text-[12px]">
                        <option value="">全部项目</option>
                        <option v-for="p in projects" :key="p.id" :value="p.id">{{ p.name }}</option>
                    </select>
                    <select v-model="ledgerKind" class="field !w-auto !py-1.5 !text-[12px]">
                        <option value="">全部类型</option>
                        <option value="decision">提议</option>
                        <option value="gate">门禁</option>
                        <option value="review">复核</option>
                        <option value="run">执行</option>
                        <option value="task">任务动作</option>
                    </select>
                    <button class="btn-quiet !py-1.5 text-[12px]" type="button" @click="loadLedger">刷新</button>
                </div>

                <p v-if="ledgerLoading" class="mt-3 text-[11.5px] text-ink-faint">正在读取…</p>
                <p v-else-if="!visibleLedger.length" class="mt-3 border border-line bg-white px-5 py-10 text-center text-[12px] text-ink-faint">
                    还没有记录
                </p>
                <LedgerList v-else class="mt-3" :rows="ledgerRows" />
            </div>

            <!-- 自治 -->
            <div v-else-if="tab === 'autonomy'" class="mt-4">
                <p class="text-[11px] text-ink-faint">
                    三级开关：全局 → 项目 → 动作。高风险动作仍走项目经理 / 部门经理确认，不受这里影响。
                </p>
                <div class="mt-2 shell-card px-4 py-3">
                    <div class="flex flex-wrap items-center gap-3">
                        <div>
                            <p class="text-[13px] text-ink">全局开关</p>
                            <p class="text-[10.5px] text-ink-faint">关掉后所有项目立即停止自动动作，已经开始的执行不受影响。</p>
                        </div>
                        <button
                            class="ml-auto border px-2.5 py-1 text-[12px]"
                            :class=" globalEnabled ? 'border-emerald-600/30 bg-emerald-50 text-emerald-700' : 'border-danger/40 bg-danger-soft text-danger'"
                            type="button"
                            @click="globalEnabled = !globalEnabled"
                        >
                            {{ globalEnabled ? "已开启" : "已停用" }}
                        </button>
                    </div>
                    <div class="mt-3 flex flex-wrap items-center gap-4 border-t border-line pt-3">
                        <label
                            v-for="label in autonomyLabels"
                            :key="label.key"
                            class="flex items-center gap-2 text-[12px] text-ink-soft"
                        >
                            <input v-model="actionToggles[label.key]" type="checkbox" />
                            {{ label.label }}
                            <span class="font-mono text-[10px] text-ink-faint">{{ label.key }}</span>
                        </label>
                        <button
                            class="btn-solid ml-auto !py-1.5 text-[12px]"
                            type="button"
                            :disabled="autonomySaving"
                            @click="saveGlobalAutonomy"
                        >
                            {{ autonomySaving ? "保存中…" : "保存" }}
                        </button>
                    </div>
                    <p class="mt-2 text-[10.5px] text-ink-faint">更新于 {{ fmtTime(autonomy?.global.updated_at) }}</p>
                </div>

                <div class="mt-3 grid gap-3 lg:grid-cols-[0.9fr_1.1fr]">
                    <div class="shell-card">
                        <header class="flex items-center justify-between border-b border-line px-4 py-2.5">
                            <h3 class="font-display text-[14px] text-ink">项目开关</h3>
                            <span class="text-[10.5px] text-ink-faint">默认关闭，逐项目启用</span>
                        </header>
                        <ul class="max-h-[420px] divide-y divide-line overflow-auto">
                            <li
                                v-for="p in autonomy?.projects ?? []"
                                :key="p.id"
                                class="flex items-center gap-2 px-4 py-2.5 text-[12px]"
                            >
                                <div class="min-w-0">
                                    <p class="truncate text-ink">{{ p.name }}</p>
                                    <p class="text-[10.5px] text-ink-faint">{{ p.code }} · {{ p.status }}</p>
                                </div>
                                <button
                                    class="ml-auto shrink-0 border px-2 py-0.5 text-[11px]"
                                    :class="p.enabled ? 'border-emerald-600/30 bg-emerald-50 text-emerald-700' : 'border-line bg-paper text-ink-faint'"
                                    type="button"
                                    @click="toggleProjectAutonomy(p.id, p.enabled)"
                                >
                                    {{ p.enabled ? "已开启" : "已关闭" }}
                                </button>
                            </li>
                            <li v-if="!(autonomy?.projects.length)" class="px-4 py-8 text-center text-[12px] text-ink-faint">
                                没有在办项目。
                            </li>
                        </ul>
                    </div>
                    <div class="shell-card">
                        <header class="flex items-center justify-between border-b border-line px-4 py-2.5">
                            <h3 class="font-display text-[14px] text-ink">最近自动动作</h3>
                            <span class="text-[10.5px] text-ink-faint">{{ autonomy?.actions.length ?? 0 }} 条</span>
                        </header>
                        <ul class="max-h-[420px] divide-y divide-line overflow-auto">
                            <li v-for="act in autonomy?.actions ?? []" :key="act.id" class="px-4 py-2.5 text-[12px]">
                                <div class="flex flex-wrap items-center gap-2">
                                    <span class="rounded border px-1.5 py-0.5 text-[10.5px]" :class="statusTone(act.status)">{{ act.status }}</span>
                                    <span class="text-ink">{{ autonomyActionLabel(act.action) }}</span>
                                    <span class="text-[10.5px] text-ink-faint">{{ act.project_name }}</span>
                                    <button
                                        v-if="act.status === '已执行' && act.reversible"
                                        class="btn-quiet ml-auto !px-2 !py-0.5 text-[11px]"
                                        type="button"
                                        :disabled="rollingBack === act.id"
                                        @click="rollbackAction(act.id)"
                                    >
                                        回滚
                                    </button>
                                </div>
                                <p class="mt-0.5 text-[11px] text-ink-soft">{{ act.summary }}</p>
                                <p class="mt-0.5 text-[10px] text-ink-faint">
                                    {{ fmtTime(act.created_at) }}<span v-if="act.rollback_note"> · 已回滚：{{ act.rollback_note }}</span>
                                </p>
                            </li>
                            <li v-if="!(autonomy?.actions.length)" class="px-4 py-8 text-center text-[12px] text-ink-faint">
                                还没有自动动作；开启项目自治后，下一轮扫描会记录在这里。
                            </li>
                        </ul>
                    </div>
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
                                    <span class="rounded border border-line bg-paper px-1.5 py-0.5 font-mono text-[10.5px]">[{{ hit.ref }}]</span>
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
                    <h3 class="font-display text-[15px] text-ink">效能洞察</h3>
                    <span class="text-[11px] text-ink-faint">
                        近 {{ insights?.window_days ?? 90 }} 天；估算偏差超过 ±30% 会进入自动校准
                    </span>
                </div>
                <div class="mt-2 grid gap-3 lg:grid-cols-[1.15fr_0.85fr]">
                    <div class="shell-card overflow-x-auto">
                        <header class="flex items-center justify-between border-b border-line px-4 py-2.5">
                            <h3 class="font-display text-[14px] text-ink">任务类型估算</h3>
                            <span class="text-[10.5px] text-ink-faint">实际 / 估算</span>
                        </header>
                        <table class="w-full min-w-[540px] text-[12px]">
                            <thead class="border-b border-line bg-[#f8fbfe] text-left text-[10.5px] tracking-[0.06em] text-ink-faint uppercase">
                                <tr>
                                    <th class="px-4 py-2 font-medium">类型</th>
                                    <th class="px-4 py-2 font-medium">完成</th>
                                    <th class="px-4 py-2 font-medium">有工时</th>
                                    <th class="px-4 py-2 font-medium">平均估算</th>
                                    <th class="px-4 py-2 font-medium">平均实际</th>
                                    <th class="px-4 py-2 font-medium">偏差</th>
                                    <th class="px-4 py-2 font-medium">返工</th>
                                </tr>
                            </thead>
                            <tbody class="divide-y divide-line">
                                <tr v-for="stat in insights?.task_types ?? []" :key="stat.code">
                                    <td class="px-4 py-2 text-ink">
                                        {{ stat.name }}
                                        <span class="ml-1 font-mono text-[10px] text-ink-faint">{{ stat.code }}</span>
                                    </td>
                                    <td class="px-4 py-2 text-ink-soft">{{ stat.done }}</td>
                                    <td class="px-4 py-2 text-ink-soft">{{ stat.samples }}</td>
                                    <td class="px-4 py-2 text-ink-soft">{{ stat.avg_estimate || "—" }}</td>
                                    <td class="px-4 py-2 text-ink-soft">{{ stat.avg_actual || "—" }}</td>
                                    <td class="px-4 py-2" :class="ratioTone(stat.ratio)">{{ fmtRatio(stat.ratio) }}</td>
                                    <td class="px-4 py-2 text-ink-soft">{{ stat.rework }}</td>
                                </tr>
                                <tr v-if="!(insights?.task_types.length)">
                                    <td colspan="7" class="px-4 py-6 text-center text-[11.5px] text-ink-faint">
                                        还没有完成的任务。
                                    </td>
                                </tr>
                            </tbody>
                        </table>
                    </div>
                    <div class="shell-card">
                        <header class="flex items-center justify-between border-b border-line px-4 py-2.5">
                            <h3 class="font-display text-[14px] text-ink">成员负载</h3>
                            <span class="text-[10.5px] text-ink-faint">在办任务</span>
                        </header>
                        <ul class="max-h-[300px] divide-y divide-line overflow-auto">
                            <li v-for="member in insights?.member_loads ?? []" :key="member.user_id" class="flex items-center gap-2 px-4 py-2.5 text-[12px]">
                                <span class="text-ink">{{ member.name }}</span>
                                <span class="text-[10.5px] text-ink-faint">{{ member.job_type }}</span>
                                <span class="ml-auto text-ink-soft">
                                    {{ member.open_tasks }} 个在办<span v-if="member.overdue" class="text-danger"> · {{ member.overdue }} 逾期</span>
                                </span>
                            </li>
                            <li v-if="!(insights?.member_loads.length)" class="px-4 py-6 text-center text-[11.5px] text-ink-faint">
                                没有在办任务。
                            </li>
                        </ul>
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
                        <thead class="border-b border-line bg-[#f8fbfe] text-left text-[10.5px] tracking-[0.06em] text-ink-faint uppercase">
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
                                    <span v-if="item.last_status" class="rounded border px-1.5 py-0.5 text-[10.5px]" :class="statusTone(item.last_status)">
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
                                            class="btn-quiet !px-2 !py-0.5 text-[11px] !text-danger"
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
                                <span class="rounded border px-1.5 py-0.5 text-[10.5px]" :class="statusTone(run.status)">{{ run.status }}</span>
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
                                        :class="check.passed ? 'text-ink-soft' : 'text-danger'"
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

        <div v-if="agentFormOpen" class="fixed inset-0 z-40 flex items-center justify-center bg-navy/40 px-4" @click.self="agentFormOpen = false">
            <div class="w-full max-w-[460px] rounded-xl border border-line bg-white shadow-[0_24px_64px_rgba(18,49,78,0.24)]">
                <header class="flex items-start justify-between border-b border-line px-5 py-3.5">
                    <div>
                        <h3 class="font-display text-[15px] text-ink">配置智能体</h3>
                        <p class="mt-0.5 text-[11px] text-ink-faint">改名和换模型在 runner 下一次认领任务时生效。</p>
                    </div>
                    <button class="text-[18px] leading-none text-ink-faint hover:text-ink" type="button" @click="agentFormOpen = false">×</button>
                </header>
                <div class="space-y-3 px-5 py-4">
                    <label class="flex flex-col gap-1">
                        <span class="text-[10px] tracking-[0.08em] text-ink-faint uppercase">名称</span>
                        <input v-model="agentForm.name" class="field !py-1.5 !text-[12.5px]" placeholder="例如：项目策划执行者" />
                    </label>
                    <label class="flex flex-col gap-1">
                        <span class="text-[10px] tracking-[0.08em] text-ink-faint uppercase">模型名</span>
                        <input v-model="agentForm.model_name" class="field font-mono !py-1.5 !text-[12px]" placeholder="deepseek-v4.1-flash" />
                    </label>
                    <label class="flex flex-col gap-1">
                        <span class="text-[10px] tracking-[0.08em] text-ink-faint uppercase">并发</span>
                        <input v-model.number="agentForm.concurrency" class="field !py-1.5 !text-[12.5px]" type="number" min="1" max="4" />
                        <span class="text-[10.5px] text-ink-faint">技能任务耗时长，建议保持 1。</span>
                    </label>
                </div>
                <footer class="flex justify-end gap-2 border-t border-line px-5 py-3">
                    <button class="btn-quiet !py-1.5 text-[12px]" type="button" @click="agentFormOpen = false">取消</button>
                    <button class="btn-solid !py-1.5 text-[12px]" type="button" :disabled="agentSaving" @click="saveAgentForm">
                        {{ agentSaving ? "保存中…" : "保存" }}
                    </button>
                </footer>
            </div>
        </div>

    </section>
</template>