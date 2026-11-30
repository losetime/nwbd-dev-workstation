<script setup lang="ts">
/** 我的待办：待处理（例外）+ 执行监控。 */
import { computed, onMounted, ref } from "vue";
import { useRouter } from "vue-router";

import {
    decideProjectDecision,
    listTodos,
    type ExecutionItem,
    type PendingItem,
    type PendingKind,
    type TodoCounts,
} from "@/@api/todos";
import { useToast } from "@/composables/useToast";
import { fmtDate } from "@/utils/project";

const router = useRouter();
const toast = useToast();

const loading = ref(true);
const error = ref("");
const pending = ref<PendingItem[]>([]);
const executions = ref<ExecutionItem[]>([]);
const counts = ref<TodoCounts>({ pending: 0, running: 0, total: 0 });
const filter = ref<"all" | PendingKind>("all");
const deciding = ref("");

const KINDS: { key: PendingKind; label: string }[] = [
    { key: "decision", label: "待确认提议" },
    { key: "execution", label: "执行失败" },
    { key: "needs_input", label: "待补充输入" },
    { key: "review", label: "复核升级" },
    { key: "gate", label: "门禁驳回" },
    { key: "archive", label: "待归档" },
    { key: "overdue", label: "逾期" },
];

const kindCounts = computed(() => {
    const out: Record<string, number> = {};
    for (const item of pending.value) out[item.kind] = (out[item.kind] ?? 0) + 1;
    return out;
});

const visible = computed(() =>
    filter.value === "all" ? pending.value : pending.value.filter((i) => i.kind === filter.value),
);

async function load(): Promise<void> {
    loading.value = true;
    error.value = "";
    try {
        const data = await listTodos();
        pending.value = data.pending ?? [];
        executions.value = data.executions ?? [];
        counts.value = data.counts;
    } catch (err) {
        error.value = err instanceof Error ? err.message : "加载失败";
    } finally {
        loading.value = false;
    }
}

function open(item: PendingItem): void {
    if (item.target_type === "task" && item.target_id) {
        void router.push(`/tasks/${item.target_id}`);
        return;
    }
    if (item.project_id) void router.push(`/projects/${item.project_id}`);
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

function runHint(run: ExecutionItem): string {
    if (run.status === "运行中") return run.progress || "启动中…";
    if (run.status === "等待输入") return (run.error || "等待补充输入").replace(/^等待补充输入：/, "");
    return run.error || "已完成";
}
function fmtTime(value: string): string {
    if (!value) return "";
    const d = new Date(value);
    if (Number.isNaN(d.getTime())) return value.slice(0, 16).replace("T", " ");
    return d.toLocaleString("zh-CN", {
        month: "2-digit",
        day: "2-digit",
        hour: "2-digit",
        minute: "2-digit",
        hour12: false,
    });
}

function statusTone(status: string): string {
    if (status === "运行中") return "border-info/40 bg-blue-50 text-info";
    if (status === "等待输入") return "border-amber-500/40 bg-amber-50 text-amber-700";
    if (status === "成功") return "border-emerald-600/30 bg-emerald-50 text-emerald-700";
    return "border-accent/40 bg-accent-soft text-accent";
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
            <button class="btn-quiet !py-1.5 text-[12px]" type="button" @click="load">刷新</button>
        </header>

        <div class="mt-4 flex flex-wrap items-center gap-3 text-[11.5px] text-ink-soft">
            <span class="border border-line bg-white px-2 py-1">
                待处理 <b class="ml-1 text-[13px] text-ink">{{ counts.pending }}</b>
            </span>
            <span class="border border-line bg-white px-2 py-1">
                运行中 <b class="ml-1 text-[13px] text-ink">{{ counts.running }}</b>
            </span>
        </div>

        <div class="mt-4 grid items-start gap-4 lg:grid-cols-[minmax(0,1fr)_380px]">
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

                <p v-if="error" class="mt-3 border border-accent/30 bg-accent-soft/60 px-4 py-2 text-[12px] text-accent">{{ error }}</p>

                <div v-if="loading" class="mt-4 border border-line bg-white px-5 py-16 text-center text-[12.5px] text-ink-faint">
                    正在加载…
                </div>
                <div v-else-if="!visible.length" class="mt-4 border border-line bg-white px-5 py-16 text-center text-[12.5px] text-ink-faint">
                    当前没有待处理事项
                </div>
                <ul v-else class="mt-4 divide-y divide-line border border-line bg-white">
                    <li
                        v-for="item in visible"
                        :key="`${item.kind}-${item.target_id}`"
                        class="px-5 py-3 text-[12.5px] transition-colors hover:bg-paper"
                    >
                        <div class="flex flex-wrap items-center gap-2">
                            <span class="border border-line bg-paper px-1.5 py-0.5 text-[10.5px] text-ink-soft">{{ item.label }}</span>
                            <span class="min-w-0 flex-1 cursor-pointer truncate text-ink" @click="open(item)">{{ item.title }}</span>
                            <span v-if="item.level" class="shrink-0 text-[10.5px] text-ink-faint">{{ item.level }}</span>
                            <span class="shrink-0 text-[11px] text-ink-faint">{{ item.project_name }}</span>
                        </div>
                        <div class="mt-1 flex flex-wrap items-center gap-x-3 text-[10.5px] text-ink-faint">
                            <span class="min-w-0 flex-1">{{ item.detail }}</span>
                            <span>{{ fmtDate(item.occurred_at) }}</span>
                            <template v-if="item.kind === 'decision'">
                                <button
                                    class="btn-solid !px-2 !py-0.5 text-[10.5px]"
                                    type="button"
                                    :disabled="deciding === item.target_id"
                                    @click.stop="decide(item, '已批准')"
                                >
                                    批准
                                </button>
                                <button
                                    class="btn-quiet !px-2 !py-0.5 text-[10.5px]"
                                    type="button"
                                    :disabled="deciding === item.target_id"
                                    @click.stop="decide(item, '已拒绝')"
                                >
                                    拒绝
                                </button>
                            </template>
                            <span v-else class="cursor-pointer hover:text-ink" @click="open(item)">查看 →</span>
                        </div>
                    </li>
                </ul>
            </div>

            <!-- 右：执行监控 -->
            <aside class="min-w-0 lg:sticky lg:top-4">
                <header class="flex items-center justify-between">
                    <h2 class="font-display text-[15px] text-ink">执行监控</h2>
                    <span class="text-[10px] text-ink-faint">最近 20 条</span>
                </header>
                <div v-if="!executions.length" class="mt-2 border border-line bg-white px-4 py-10 text-center text-[11.5px] text-ink-faint">
                    还没有执行记录
                </div>
                <ul v-else class="mt-2 divide-y divide-line border border-line bg-white">
                    <li v-for="run in executions" :key="run.run_id" class="relative px-3 py-2.5 text-[12px]">
                        <div class="flex items-center gap-2">
                            <span class="border px-1.5 py-0.5 text-[10px]" :class="statusTone(run.status)">{{ run.status }}</span>
                            <a class="min-w-0 flex-1 cursor-pointer truncate text-ink hover:underline" @click="router.push(`/tasks/${run.task_id}`)">
                                {{ run.task_name }}
                            </a>
                            <span v-if="run.attempt > 1" class="shrink-0 border border-line bg-paper px-1 py-0.5 text-[10px] text-ink-faint">第 {{ run.attempt }} 次</span>
                            <span class="shrink-0 text-[10px] text-ink-faint">{{ run.project_name }}</span>
                        </div>
                        <div class="mt-1 flex items-center gap-x-3 text-[10.5px] text-ink-faint">
                            <span class="min-w-0 flex-1 truncate">{{ runHint(run) }}</span>
                            <span v-if="run.actor" class="shrink-0">{{ run.actor }}</span>
                            <span class="shrink-0">{{ fmtTime(run.started_at) }}</span>
                            <details v-if="run.log_tail || run.progress" class="shrink-0">
                                <summary class="cursor-pointer select-none text-ink-soft">日志</summary>
                                <pre class="absolute right-0 z-10 mt-1 max-h-[240px] w-[320px] overflow-auto whitespace-pre-wrap border border-line bg-white p-2 text-[10px] leading-relaxed text-ink-soft shadow-[0_8px_24px_rgba(18,19,22,0.12)]">{{ run.log_tail || run.progress }}</pre>
                            </details>
                        </div>
                    </li>
                </ul>
            </aside>
        </div>    </section>
</template>
