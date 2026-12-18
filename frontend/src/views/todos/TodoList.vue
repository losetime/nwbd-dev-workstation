<script setup lang="ts">
/** 我的待办：待处理（例外）+ 执行监控。 */
import { computed, onMounted, onUnmounted, ref } from "vue";
import { useRouter } from "vue-router";

import {
    confirmInboundNotice,
    decideProjectDecision,
    listTodos,
    markTodoDone,
    rejectInboundNotice,
    type PendingItem,
    type PendingKind,
    type RecentExecution,
    type RunningExecution,
    type TodoCounts,
} from "@/@api/todos";
import { dismissTaskRestart, restartTask } from "@/@api/tasks";
import FilePreview from "@/components/file/FilePreview.vue";
import ProjectStartConfirmModal from "@/components/project/ProjectStartConfirmModal.vue";
import Modal from "@/components/ui/Modal.vue";
import { useCapabilities } from "@/composables/useCapabilities";
import { useToast } from "@/composables/useToast";
import { fmtDate, relativeTime } from "@/utils/project";

const router = useRouter();
const toast = useToast();
const { has: hasCap } = useCapabilities();

const loading = ref(true);
const error = ref("");
const pending = ref<PendingItem[]>([]);
const running = ref<RunningExecution[]>([]);
const recent = ref<RecentExecution[]>([]);
const expandedRun = ref("");
const counts = ref<TodoCounts>({ pending: 0, running: 0, total: 0 });
const filter = ref<FilterKey>("all");
const deciding = ref("");
const restarting = ref("");
const dismissingTodo = ref("");
const confirmingNotice = ref("");
const rejectTarget = ref<PendingItem | null>(null);
const startConfirmItem = ref<PendingItem | null>(null);
/** 比价文件预览（与产出预览同款弹窗） */
const comparePreviewOpen = ref(false);
const comparePreviewName = ref("");
const comparePreviewUrl = ref("");
const comparePreviewFileUrl = ref("");
const rejectReason = ref("");
const monitorOpen = ref(false);
let monitorTimer: number | undefined;

function fmtTime(value: string): string {
    if (!value) return "";
    const d = new Date(value);
    if (Number.isNaN(d.getTime())) return value.slice(5, 16).replace("T", " ");
    return d.toLocaleString("zh-CN", {
        month: "2-digit",
        day: "2-digit",
        hour: "2-digit",
        minute: "2-digit",
        hour12: false,
    });
}

type FilterKey = "all" | PendingKind | "inbound";
const KINDS: { key: FilterKey; label: string }[] = [
    { key: "decision", label: "待确认提议" },
    { key: "execution", label: "执行失败" },
    { key: "needs_input", label: "待补充输入" },
    { key: "review", label: "复核升级" },
    { key: "gate", label: "门禁驳回" },
    { key: "restart", label: "任务重启" },
    { key: "artifact_confirm", label: "产出待确认" },
    { key: "artifact_uploaded", label: "产出已上传" },
    { key: "task_missing_owner", label: "任务缺少负责人" },
    { key: "inbound", label: "外部入站事项" },
    { key: "overdue", label: "逾期" },
];

/** 外部入站事项的真实 kind：后端按业务类型下发（price_compare / quality_review_reject），
 *  "inbound" 只是分类页签的 key，不是 item.kind。 */
const INBOUND_KINDS = new Set<string>(["inbound", "price_compare", "quality_review_reject"]);

function matchesFilter(kind: string, key: FilterKey): boolean {
    if (key === "inbound") return INBOUND_KINDS.has(kind);
    return kind === key;
}

const kindCounts = computed(() => {
    const out: Record<string, number> = {};
    for (const item of pending.value) {
        const key = INBOUND_KINDS.has(item.kind) ? "inbound" : item.kind;
        out[key] = (out[key] ?? 0) + 1;
    }
    return out;
});

const visible = computed(() =>
    filter.value === "all" ? pending.value : pending.value.filter((i) => matchesFilter(i.kind, filter.value)),
);

async function load(silent = false): Promise<void> {
    if (!silent) loading.value = true;
    error.value = "";
    try {
        const data = await listTodos();
        pending.value = data.pending ?? [];
        running.value = data.running ?? [];
        recent.value = data.recent ?? [];
        counts.value = data.counts;
    } catch (err) {
        error.value = err instanceof Error ? err.message : "加载失败";
    } finally {
        if (!silent) loading.value = false;
    }
}

function open(item: PendingItem): void {
    if (item.kind === "task_missing_owner") {
        goPersonnel(item);
        return;
    }
    if (item.target_type === "task" && item.target_id) {
        void router.push(`/tasks/${item.target_id}`);
        return;
    }
    if (item.project_id) void router.push(`/projects/${item.project_id}`);
}

/** 去项目详情并自动打开「项目人员」弹窗。 */
function goPersonnel(item: PendingItem): void {
    if (!item.project_id) return;
    void router.push({ path: `/projects/${item.project_id}`, query: { focus: "personnel" } });
}

async function decide(item: PendingItem, status: "已批准" | "已拒绝"): Promise<void> {
    if (deciding.value) return;
    deciding.value = item.target_id;
    try {
        await decideProjectDecision(item.project_id, item.target_id, status);
        toast.success(status === "已批准" ? "已批准" : "已拒绝");
        await load();
    } catch (err) {
        toast.error(err instanceof Error ? err.message : "处理失败");
    } finally {
        deciding.value = "";
    }
}

/** 点击待确认提议的「确认」：项目启动先弹二次确认框。 */
function openDecisionConfirm(item: PendingItem): void {
    if (item.action === "project.start") {
        startConfirmItem.value = item;
        return;
    }
    void decide(item, "已批准");
}

function confirmProjectStart(): void {
    const item = startConfirmItem.value;
    if (!item) return;
    startConfirmItem.value = null;
    void decide(item, "已批准");
}

/** 04 退回后负责人确认重启任务。 */
async function restart(item: PendingItem): Promise<void> {
    if (!item.target_id || restarting.value) return;
    restarting.value = item.target_id;
    try {
        const res = await restartTask(item.target_id);
        toast.success(`任务已重启，开始第 ${res.attempt} 次执行`);
        await load();
    } catch (err) {
        toast.error(err instanceof Error ? err.message : "重启任务失败");
    } finally {
        restarting.value = "";
    }
}

/** 暂不重启。 */
async function dismissRestart(item: PendingItem): Promise<void> {
    if (!item.target_id || restarting.value) return;
    restarting.value = item.target_id;
    try {
        await dismissTaskRestart(item.target_id);
        toast.success("已标记暂不重启");
        await load();
    } catch (err) {
        toast.error(err instanceof Error ? err.message : "操作失败");
    } finally {
        restarting.value = "";
    }
}

/** 标记「产出已上传」待办已处理。 */
async function dismissUploaded(item: PendingItem): Promise<void> {
    const todoID = item.todo_id || item.target_id;
    if (!todoID || dismissingTodo.value) return;
    dismissingTodo.value = todoID;
    try {
        await markTodoDone(todoID);
        toast.success("已标记为已处理");
        await load();
    } catch (err) {
        toast.error(err instanceof Error ? err.message : "操作失败");
    } finally {
        dismissingTodo.value = "";
    }
}

/** 待处理标签按类型着色。 */

async function confirmNotice(item: PendingItem): Promise<void> {
    const id = item.notice_id || "";
    if (!id || confirmingNotice.value) return;
    confirmingNotice.value = id;
    try {
        await confirmInboundNotice(id);
        toast.success("已确认");
        await load();
    } catch (err) {
        toast.error(err instanceof Error ? err.message : "确认失败");
    } finally {
        confirmingNotice.value = "";
    }
}

/** 打开比价文件预览：优先 kkFileView 弹窗（与其他预览一致）；未配预览服务时回退直链。 */
function openCompareFile(item: PendingItem): void {
    if (!item.file_url) return;
    if (!item.preview_url) {
        window.open(item.file_url, "_blank", "noopener");
        return;
    }
    const name = decodeURIComponent(item.file_url.split("/").pop() || "比价文件");
    comparePreviewName.value = name;
    comparePreviewUrl.value = item.preview_url;
    comparePreviewFileUrl.value = item.file_url;
    comparePreviewOpen.value = true;
}

function openReject(item: PendingItem): void {
    rejectTarget.value = item;
    rejectReason.value = "";
}

async function submitReject(): Promise<void> {
    const item = rejectTarget.value;
    const id = item?.notice_id || "";
    const reason = rejectReason.value.trim();
    if (!item || !id || !reason || confirmingNotice.value) return;
    confirmingNotice.value = id;
    try {
        await rejectInboundNotice(id, reason);
        toast.success("已拒绝");
        rejectTarget.value = null;
        rejectReason.value = "";
        await load();
    } catch (err) {
        toast.error(err instanceof Error ? err.message : "拒绝失败");
    } finally {
        confirmingNotice.value = "";
    }
}

function kindTone(kind: string): string {
    if (kind === "execution" || kind === "gate" || kind === "overdue") {
        return "border-danger/40 bg-danger-soft text-danger";
    }
    if (kind === "decision" || kind === "needs_input" || kind === "artifact_confirm" || kind === "task_missing_owner" || kind === "price_compare" || kind === "quality_review_reject") {
        return "border-amber-500/40 bg-amber-50 text-amber-700";
    }
    if (kind === "artifact_uploaded") {
        return "border-emerald-600/30 bg-emerald-50 text-emerald-700";
    }
    if (kind === "review") {
        return "border-sky-500/30 bg-sky-50 text-sky-700";
    }
    return "border-line bg-paper text-ink-soft";
}

function openMonitor(): void {
    monitorOpen.value = true;
    void load(true);
    if (monitorTimer) window.clearInterval(monitorTimer);
    monitorTimer = window.setInterval(() => void load(true), 10000);
}

function closeMonitor(): void {
    monitorOpen.value = false;
    expandedRun.value = "";
    if (monitorTimer) {
        window.clearInterval(monitorTimer);
        monitorTimer = undefined;
    }
}

onUnmounted(closeMonitor);

function toggleLog(runId: string): void {
    expandedRun.value = expandedRun.value === runId ? "" : runId;
}

function heartbeatMinutes(row: RunningExecution): number {
    const ref = row.heartbeat_at;
    if (!ref) return -1;
    const time = new Date(ref).getTime();
    if (Number.isNaN(time)) return -1;
    return Math.max(0, Math.floor((Date.now() - time) / 60000));
}

function heartbeatText(row: RunningExecution): string {
    const minutes = heartbeatMinutes(row);
    if (minutes < 0) return "尚未上报";
    return minutes < 1 ? "刚刚" : `${minutes} 分钟前`;
}

function heartbeatLabel(row: RunningExecution): string {
    const minutes = heartbeatMinutes(row);
    if (minutes < 0) return "启动中";
    if (minutes < 2) return "心跳正常";
    if (minutes < 10) return "长时间无进展";
    return "可能已中断";
}

function heartbeatTone(row: RunningExecution): string {
    const minutes = heartbeatMinutes(row);
    if (minutes < 0) return "text-ink-faint";
    if (minutes < 2) return "text-emerald-700";
    if (minutes < 10) return "text-amber-700";
    return "text-danger";
}

function openRunningTask(row: RunningExecution): void {
    closeMonitor();
    void router.push(`/tasks/${row.task_id}`);
}

onMounted(() => {
    void load();
});
</script>

<template>
    <section class="mx-auto max-w-[1080px]">
        <header class="flex flex-wrap items-end justify-between gap-3">
            <div>
                <h1 class="font-display text-[26px] leading-tight tracking-tight text-ink">我的待办</h1>
                <p class="mt-1 text-[11.5px] text-ink-faint">
                    需要我处理的事项（按我参与的项目过滤）和平台执行中的任务。
                </p>
            </div>
            <button class="btn-quiet !py-1.5 text-[12px]" type="button" @click="load()">刷新</button>
        </header>

        <div class="mt-4 flex flex-wrap items-center gap-3 text-[11.5px] text-ink-soft">
            <span class="rounded border border-line bg-white px-2 py-1">
                待处理 <b class="ml-1 text-[13px] text-ink">{{ counts.pending }}</b>
            </span>
            <button class="rounded border border-line bg-white px-2 py-1 hover:border-accent" type="button" @click="openMonitor">
                运行中 <b class="ml-1 text-[13px] text-ink">{{ counts.running }}</b>
            </button>
        </div>

        <div class="mt-4">
            <!-- 左：待处理 -->
            <div class="min-w-0">
                <div class="flex flex-nowrap items-center gap-0.5 overflow-x-auto border-b border-line">
                    <button
                        class="shrink-0 whitespace-nowrap px-2.5 py-2 text-[12px] transition-colors"
                        :class="filter === 'all' ? 'border-b-2 border-accent text-ink' : 'text-ink-soft hover:text-ink'"
                        type="button"
                        @click="filter = 'all'"
                    >
                        全部
                        <span class="ml-1 text-[10.5px] text-ink-faint">{{ pending.length }}</span>
                    </button>
                    <button
                        v-for="k in KINDS"
                        :key="k.key"
                        class="shrink-0 whitespace-nowrap px-2.5 py-2 text-[12px] transition-colors"
                        :class="filter === k.key ? 'border-b-2 border-accent text-ink' : 'text-ink-soft hover:text-ink'"
                        type="button"
                        @click="filter = k.key"
                    >
                        {{ k.label }}
                        <span class="ml-1 text-[10.5px] text-ink-faint">{{ kindCounts[k.key] ?? 0 }}</span>
                    </button>
                </div>

                <p v-if="error" class="rounded-md mt-3 border border-danger/30 bg-danger-soft/60 px-4 py-2 text-[12px] text-danger">{{ error }}</p>

                <div v-if="loading" class="rounded-lg mt-4 border border-line bg-white px-5 py-16 text-center text-[12.5px] text-ink-faint">
                    正在加载…
                </div>
                <div v-else-if="!visible.length" class="rounded-lg mt-4 border border-line bg-white px-5 py-16 text-center text-[12.5px] text-ink-faint">
                    当前没有待处理事项
                </div>
                <ul v-else class="rounded-lg mt-4 divide-y divide-line border border-line bg-white">
                    <li
                        v-for="item in visible"
                        :key="`${item.kind}-${item.target_id}`"
                        class="px-5 py-3 text-[12.5px] transition-colors hover:bg-paper"
                    >
                        <div class="flex flex-wrap items-center gap-2">
                            <span class="rounded border px-1.5 py-0.5 text-[10.5px]" :class="kindTone(item.kind)">{{ item.label }}</span>
                            <span class="min-w-0 flex-1 cursor-pointer truncate text-ink" @click="open(item)">{{ item.title }}</span>
                            <span v-if="item.level" class="shrink-0 text-[10.5px] text-ink-faint">{{ item.level }}</span>
                            <span class="shrink-0 text-[11px] text-ink-faint">{{ item.project_name }}</span>
                        </div>
                        <div class="mt-1 flex flex-wrap items-center gap-x-3 text-[10.5px] text-ink-faint">
                            <span class="min-w-0 flex-1">{{ item.detail }}</span>
                            <span>创建 {{ fmtDate(item.occurred_at) }}</span>
                            <span v-if="item.updated_at && Date.parse(item.updated_at) - Date.parse(item.occurred_at) > 3600000">
                                最近检查 {{ relativeTime(item.updated_at) }}
                            </span>
                            <template v-if="item.kind === 'decision'">
                                <button
                                    v-if="hasCap('todo-center', 'APPROVE')"
                                    class="btn-solid !px-2 !py-0.5 text-[10.5px]"
                                    type="button"
                                    :disabled="deciding === item.target_id"
                                    @click.stop="openDecisionConfirm(item)"
                                >
                                    确认
                                </button>
                            </template>
                            <template v-else-if="item.kind === 'restart'">
                                <button
                                    class="btn-solid !px-2 !py-0.5 text-[10.5px]"
                                    type="button"
                                    :disabled="restarting === item.target_id"
                                    @click.stop="restart(item)"
                                >
                                    {{ restarting === item.target_id ? "处理中…" : "重启任务" }}
                                </button>
                                <button
                                    class="btn-quiet !px-2 !py-0.5 text-[10.5px]"
                                    type="button"
                                    :disabled="restarting === item.target_id"
                                    @click.stop="dismissRestart(item)"
                                >
                                    暂不重启
                                </button>
                            </template>
                            <template v-else-if="item.kind === 'artifact_confirm'">
                                <button
                                    class="btn-solid !px-2 !py-0.5 text-[10.5px]"
                                    type="button"
                                    @click.stop="open(item)"
                                >
                                    去确认
                                </button>
                            </template>
                            <template v-else-if="item.kind === 'artifact_uploaded'">
                                <button
                                    class="btn-quiet !px-2 !py-0.5 text-[10.5px]"
                                    type="button"
                                    :disabled="dismissingTodo === item.target_id"
                                    @click.stop="dismissUploaded(item)"
                                >
                                    {{ dismissingTodo === item.target_id ? "处理中…" : "知道了" }}
                                </button>
                            </template>
                            <template v-else-if="item.kind === 'task_missing_owner'">
                                <button
                                    class="btn-solid !px-2 !py-0.5 text-[10.5px]"
                                    type="button"
                                    @click.stop="goPersonnel(item)"
                                >
                                    去加人
                                </button>
                            </template>
                            <template v-else-if="item.kind === 'price_compare'">
                                <button
                                    v-if="item.file_url"
                                    class="!px-1 !py-0.5 text-[10.5px] text-accent hover:underline"
                                    type="button"
                                    @click.stop="openCompareFile(item)"
                                >查看比价文件</button>
                                <a
                                    v-if="item.file_url && item.preview_url"
                                    class="!px-1 !py-0.5 text-[10.5px] text-ink-faint hover:underline"
                                    :href="item.file_url"
                                    target="_blank"
                                    rel="noopener noreferrer"
                                    @click.stop
                                >下载</a>
                                <button
                                    v-if="hasCap('todo-center', 'APPROVE')"
                                    class="btn-solid !px-2 !py-0.5 text-[10.5px]"
                                    type="button"
                                    :disabled="confirmingNotice === item.notice_id"
                                    @click.stop="confirmNotice(item)"
                                >通过</button>
                                <button
                                    v-if="hasCap('todo-center', 'APPROVE')"
                                    class="btn-quiet !px-2 !py-0.5 text-[10.5px]"
                                    type="button"
                                    :disabled="confirmingNotice === item.notice_id"
                                    @click.stop="openReject(item)"
                                >拒绝</button>
                            </template>
                            <template v-else-if="item.kind === 'quality_review_reject'">
                                <button
                                    v-if="hasCap('todo-center', 'APPROVE')"
                                    class="btn-solid !px-2 !py-0.5 text-[10.5px]"
                                    type="button"
                                    :disabled="confirmingNotice === item.notice_id"
                                    @click.stop="confirmNotice(item)"
                                >确认</button>
                            </template>
                            <span v-else class="cursor-pointer hover:text-ink" @click="open(item)">查看 →</span>
                        </div>
                    </li>
                </ul>
            </div>
        </div>

        <Modal :open="monitorOpen" title="执行监控" width="820px" @close="closeMonitor">
            <div class="max-h-[62vh] overflow-y-auto">
                <p v-if="!running.length" class="rounded-lg border border-line bg-paper px-4 py-10 text-center text-[12px] text-ink-faint">
                    当前没有运行中的执行
                </p>
                <ul v-else class="divide-y divide-line">
                    <li v-for="row in running" :key="row.run_id" class="py-3 text-[12px]">
                        <div class="flex flex-wrap items-center gap-2">
                            <button class="min-w-0 flex-1 truncate text-left text-ink hover:text-accent" type="button" @click="openRunningTask(row)">
                                {{ row.task_name }}
                            </button>
                            <span class="shrink-0 text-[10.5px] text-ink-faint">{{ row.project_name }}</span>
                        </div>
                        <div class="mt-1 flex flex-wrap items-center gap-x-3 gap-y-1 text-[10.5px] text-ink-faint">
                            <span>{{ row.actor || "—" }}</span>
                            <span v-if="row.skill">· {{ row.skill }}</span>
                            <span v-if="row.model">· {{ row.model }}</span>
                            <span>· 第 {{ row.attempt }} 次</span>
                            <span>· 开始 {{ fmtTime(row.started_at) }}</span>
                            <button v-if="row.log_tail" class="ml-auto text-accent" type="button" @click="toggleLog(row.run_id)">
                                {{ expandedRun === row.run_id ? "收起日志" : "查看日志" }}
                            </button>
                        </div>
                        <div class="mt-1 flex flex-wrap items-center gap-2 text-[11px]">
                            <span :class="heartbeatTone(row)">{{ heartbeatLabel(row) }} · {{ heartbeatText(row) }}</span>
                            <span v-if="row.progress" class="min-w-0 flex-1 truncate text-ink-soft">{{ row.progress }}</span>
                        </div>
                        <p v-if="row.error" class="mt-1 text-[11px] text-danger">{{ row.error }}</p>
                        <pre v-if="expandedRun === row.run_id" class="mt-2 max-h-64 overflow-auto rounded border border-line bg-paper p-3 text-[11px] leading-5 whitespace-pre-wrap">{{ row.log_tail }}</pre>
                    </li>
                </ul>

                <div class="mt-4 border-t border-line pt-3">
                    <div class="flex items-center justify-between">
                        <h3 class="text-[11px] font-medium tracking-[0.08em] text-ink-faint uppercase">最近执行</h3>
                        <span class="text-[10.5px] text-ink-faint">{{ recent.length }} 条</span>
                    </div>
                    <p v-if="!recent.length" class="mt-3 text-center text-[11.5px] text-ink-faint">最近没有执行记录</p>
                    <ul v-else class="mt-1 divide-y divide-line">
                        <li v-for="row in recent" :key="row.run_id" class="py-3 text-[12px]">
                            <div class="flex flex-wrap items-center gap-2">
                                <button class="min-w-0 flex-1 truncate text-left text-ink hover:text-accent" type="button" @click="openRunningTask(row)">
                                    {{ row.task_name }}
                                </button>
                                <span class="shrink-0 text-[10.5px] text-ink-faint">{{ row.status }}</span>
                                <span class="shrink-0 text-[10.5px] text-ink-faint">{{ row.project_name }}</span>
                            </div>
                            <div class="mt-1 flex flex-wrap items-center gap-x-3 gap-y-1 text-[10.5px] text-ink-faint">
                                <span>{{ row.actor || "—" }}</span>
                                <span v-if="row.skill">· {{ row.skill }}</span>
                                <span v-if="row.model">· {{ row.model }}</span>
                                <span>· 第 {{ row.attempt }} 次</span>
                                <span>· 开始 {{ fmtTime(row.started_at) }}</span>
                                <span v-if="row.finished_at">· 结束 {{ fmtTime(row.finished_at) }}</span>
                                <button class="ml-auto text-accent" type="button" @click="toggleLog(row.run_id)">
                                    {{ expandedRun === row.run_id ? "收起日志" : "查看日志" }}
                                </button>
                            </div>
                            <p v-if="row.error" class="mt-1 text-[11px] text-danger">{{ row.error }}</p>
                            <pre v-if="expandedRun === row.run_id" class="mt-2 max-h-64 overflow-auto rounded border border-line bg-paper p-3 text-[11px] leading-5 whitespace-pre-wrap">{{ row.log_tail || "这次执行没有保存日志" }}</pre>
                        </li>
                    </ul>
                </div>
            </div>
            <template #footer>
                <span class="mr-auto self-center text-[11px] text-ink-faint">每 10 秒自动刷新</span>
                <button class="btn-quiet !py-1.5 text-[12px]" type="button" @click="load(true)">刷新</button>
            </template>
        </Modal>

        <Modal :open="!!rejectTarget" title="拒绝比价" width="520px" @close="rejectTarget = null">
            <div class="space-y-3">
                <p class="text-[12px] text-ink-soft">请填写拒绝原因（必填），将记录到任务时间线。</p>
                <textarea
                    v-model="rejectReason"
                    class="min-h-[120px] w-full rounded-md border border-line bg-white px-3 py-2 text-[13px] text-ink outline-none focus:border-accent"
                    placeholder="请输入拒绝原因"
                />
            </div>
            <template #footer>
                <button class="btn-quiet !py-1.5 text-[12px]" type="button" @click="rejectTarget = null">取消</button>
                <button
                    class="btn-solid !py-1.5 text-[12px]"
                    type="button"
                    :disabled="!rejectReason.trim() || confirmingNotice === (rejectTarget?.notice_id || '')"
                    @click="submitReject"
                >提交拒绝</button>
            </template>
        </Modal>

        <ProjectStartConfirmModal
            :open="!!startConfirmItem"
            :project-id="startConfirmItem?.project_id || ''"
            :project-name="startConfirmItem?.project_name || ''"
            :busy="!!startConfirmItem && deciding === startConfirmItem.target_id"
            @close="startConfirmItem = null"
            @confirm="confirmProjectStart"
        />

        <FilePreview
            :open="comparePreviewOpen"
            :name="comparePreviewName"
            :file-url="comparePreviewFileUrl"
            :preview-url="comparePreviewUrl"
            @close="comparePreviewOpen = false"
        />
    </section>
</template>
