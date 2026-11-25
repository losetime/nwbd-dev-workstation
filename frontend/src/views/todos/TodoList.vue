<script setup lang="ts">
/** 我的待办：跨模块聚合，只读，点行跳到对应详情。 */
import { computed, onMounted, ref } from "vue";
import { useRouter } from "vue-router";

import { listTodos, markTodoDone, type TodoCounts, type TodoItem, type TodoType } from "@/@api/todos";
import { useToast } from "@/composables/useToast";
import { fmtDate } from "@/utils/project";

const router = useRouter();
const toast = useToast();

const loading = ref(true);
const error = ref("");
const items = ref<TodoItem[]>([]);
const counts = ref<TodoCounts>({ task: 0, issue: 0, risk: 0, approval: 0, notice: 0, total: 0 });
const filter = ref<"all" | TodoType>("all");
const marking = ref("");

/** 通知紧跟「全部」，其余按业务顺序。 */
const TYPES: { key: TodoType; label: string }[] = [
    { key: "notice", label: "通知" },
    { key: "task", label: "任务" },
    { key: "issue", label: "困难" },
    { key: "risk", label: "风险" },
    { key: "approval", label: "审批" },
];

const groups = computed(() =>
    TYPES.map((t) => ({ ...t, items: items.value.filter((i) => i.type === t.key) })).filter(
        (g) => g.items.length > 0,
    ),
);

const visibleGroups = computed(() =>
    filter.value === "all" ? groups.value : groups.value.filter((g) => g.key === filter.value),
);

function typeLabel(type: TodoType): string {
    return TYPES.find((t) => t.key === type)?.label ?? type;
}

async function load(): Promise<void> {
    loading.value = true;
    error.value = "";
    try {
        const data = await listTodos();
        items.value = data.items;
        counts.value = data.counts;
    } catch (err) {
        error.value = err instanceof Error ? err.message : "加载失败";
    } finally {
        loading.value = false;
    }
}

/** 有没有可跳转的目标：纯文本通知不跳。 */
function hasTarget(item: TodoItem): boolean {
    if (item.type === "notice") return !!item.project_id;
    return true;
}

function open(item: TodoItem): void {
    if (item.type === "task") {
        void router.push(`/tasks/${item.id}`);
    } else if (item.type === "issue") {
        void router.push("/help");
    } else if (item.type === "risk") {
        void router.push("/risks");
    } else if (item.type === "notice") {
        if (item.project_id) void router.push(`/projects/${item.project_id}`);
    } else {
        void router.push(item.kind === "change" ? "/changes" : `/tasks/${item.id}`);
    }
}

/** 手动把系统待办标记为已处理。 */
async function markDone(item: TodoItem): Promise<void> {
    if (marking.value) return;
    marking.value = item.id;
    try {
        await markTodoDone(item.id);
        toast.success("已标记处理");
        await load();
    } catch (err) {
        // 多半是别处已经处理过：轻提示 + 刷新，让这行消失
        toast.error(err instanceof Error ? err.message : "标记失败");
        await load();
    } finally {
        marking.value = "";
    }
}

function metaLine(item: TodoItem): string {
    if (item.type === "task") {
        const parts = [item.status, `计划 ${fmtDate(item.due) || "—"}`];
        if (item.subtask_total) parts.push(`子任务 ${item.subtask_done}/${item.subtask_total}`);
        return parts.join(" · ");
    }
    if (item.type === "issue") {
        return `${item.severity}级 · 上报 ${fmtDate(item.reported_on) || "—"}`;
    }
    if (item.type === "risk") {
        return `${item.level}级 · ${item.status} · 目标 ${fmtDate(item.target_date) || "—"}`;
    }
    if (item.type === "notice") {
        const what = item.kind === "project_plan" ? "创建项目策划任务" : "系统通知";
        return `${what} · 生成 ${fmtDate(item.created_at) || "—"}`;
    }
    return `${item.kind === "change" ? "变更审批" : "任务审批"} · 申请 ${fmtDate(item.applied_on) || "—"}`;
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
                    我负责的任务、待我处理的困难、我负责的风险、我发起且还在审批中的单据，以及系统通知。
                </p>
            </div>
            <button class="btn-quiet !py-1.5 text-[12px]" type="button" @click="load">刷新</button>
        </header>

        <div class="mt-4 flex flex-wrap items-center gap-1 border-b border-line">
            <button
                class="px-3 py-2 text-[12.5px] transition-colors"
                :class="filter === 'all' ? 'border-b-2 border-accent text-ink' : 'text-ink-soft hover:text-ink'"
                type="button"
                @click="filter = 'all'"
            >
                全部
                <span class="ml-1 text-[10.5px] text-ink-faint">{{ counts.total }}</span>
            </button>
            <button
                v-for="t in TYPES"
                :key="t.key"
                class="px-3 py-2 text-[12.5px] transition-colors"
                :class="filter === t.key ? 'border-b-2 border-accent text-ink' : 'text-ink-soft hover:text-ink'"
                type="button"
                @click="filter = t.key"
            >
                {{ t.label }}
                <span class="ml-1 text-[10.5px] text-ink-faint">{{ counts[t.key] }}</span>
            </button>
        </div>

        <p v-if="error" class="mt-3 border border-accent/30 bg-accent-soft/60 px-4 py-2 text-[12px] text-accent">{{ error }}</p>

        <div v-if="loading" class="mt-4 border border-line bg-white px-5 py-16 text-center text-[12.5px] text-ink-faint">
            正在加载…
        </div>
        <div
            v-else-if="!visibleGroups.length"
            class="mt-4 border border-line bg-white px-5 py-16 text-center text-[12.5px] text-ink-faint"
        >
            暂无待办
        </div>
        <div v-else class="mt-4 space-y-4">
            <section v-for="g in visibleGroups" :key="g.key" class="shell-card">
                <header class="flex items-center justify-between border-b border-line px-5 py-3">
                    <h3 class="font-display text-[15px] text-ink">{{ g.label }}</h3>
                    <span class="text-[10.5px] text-ink-faint">{{ g.items.length }} 项</span>
                </header>
                <ul class="divide-y divide-line">
                    <li
                        v-for="item in g.items"
                        :key="`${item.type}-${item.id}`"
                        class="px-5 py-3 text-[12.5px] transition-colors"
                        :class="hasTarget(item) ? 'cursor-pointer hover:bg-paper' : ''"
                        @click="hasTarget(item) && open(item)"
                    >
                        <div class="flex flex-wrap items-center gap-2">
                            <span class="min-w-0 flex-1 truncate text-ink">{{ item.title }}</span>
                            <span v-if="item.overdue" class="border border-accent/40 bg-accent-soft px-1.5 py-0.5 text-[10px] text-accent">
                                已逾期
                            </span>
                            <span class="shrink-0 text-[11px] text-ink-faint">{{ item.project_name }}</span>
                        </div>
                        <div class="mt-1 flex flex-wrap items-center gap-x-3 text-[10.5px] text-ink-faint">
                            <span>{{ typeLabel(item.type) }}</span>
                            <span>{{ metaLine(item) }}</span>
                            <span v-if="hasTarget(item)" class="ml-auto">查看 →</span>
                            <button
                                v-if="item.type === 'notice'"
                                class="btn-quiet !px-2 !py-0.5 text-[10.5px]"
                                :class="hasTarget(item) ? '' : 'ml-auto'"
                                type="button"
                                :disabled="marking === item.id"
                                @click.stop="markDone(item)"
                            >
                                {{ marking === item.id ? "处理中…" : "标记已处理" }}
                            </button>
                        </div>
                    </li>
                </ul>
            </section>
        </div>
    </section>
</template>
