<script setup lang="ts">
/** 智能体中心：身份、流程定义、领域事件、提议与决策。 */
import { computed, onMounted, ref } from "vue";

import {
    decideProposal,
    listAgents,
    listDecisions,
    listDomainEvents,
    listPlaybooks,
    setAgentStatus,
    type AgentItem,
    type DecisionItem,
    type DomainEvent,
    type EventSummary,
    type PlaybookItem,
} from "@/@api/agents";
import { useToast } from "@/composables/useToast";

const toast = useToast();

type TabKey = "agents" | "playbooks" | "events" | "decisions";
const TABS: { key: TabKey; label: string }[] = [
    { key: "agents", label: "智能体" },
    { key: "playbooks", label: "流程" },
    { key: "events", label: "事件" },
    { key: "decisions", label: "提议" },
];

const tab = ref<TabKey>("agents");
const loading = ref(true);
const error = ref("");
const acting = ref("");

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
};

const pendingDecisions = computed(() => decisions.value.filter((d) => d.status === "提议").length);

async function load(): Promise<void> {
    loading.value = true;
    error.value = "";
    try {
        const [a, p, e, d] = await Promise.all([listAgents(), listPlaybooks(), listDomainEvents(), listDecisions()]);
        agents.value = a.items;
        playbooks.value = p.items;
        events.value = e.items;
        eventSummary.value = e.summary;
        decisions.value = d.items;
    } catch (err) {
        error.value = err instanceof Error ? err.message : "加载失败";
    } finally {
        loading.value = false;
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
        toast.success(status === "已批准" ? "已批准（M0 只记录决定）" : "已拒绝");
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
    if (status === "启用" || status === "已批准" || status === "已执行" || status === "完成") {
        return "border-emerald-600/30 bg-emerald-50 text-emerald-700";
    }
    if (status === "停用" || status === "已拒绝" || status === "失败") {
        return "border-accent/40 bg-accent-soft text-accent";
    }
    if (status === "提议") return "border-amber-500/40 bg-amber-50 text-amber-700";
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
                @click="tab = t.key"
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
            <div v-else class="mt-4">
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
        </template>
    </section>
</template>
