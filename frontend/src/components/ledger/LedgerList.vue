<script setup lang="ts">
/** 台账/执行监控共用的一行式列表：类型、标题、项目、详情、执行人、时间。 */
export interface LedgerRowView {
    key: string;
    badge: string;
    title: string;
    project: string;
    detail: string;
    actor: string;
    at: string;
}

defineProps<{ rows: LedgerRowView[] }>();

/** 标签按语义着色：执行状态、台账类型各用一套固定颜色。 */
const BADGE_TONES: Record<string, string> = {
    运行中: "border-blue-500/30 bg-blue-50 text-blue-700",
    成功: "border-emerald-600/30 bg-emerald-50 text-emerald-700",
    失败: "border-accent/40 bg-accent-soft text-accent",
    等待输入: "border-amber-500/40 bg-amber-50 text-amber-700",
    提议: "border-amber-500/40 bg-amber-50 text-amber-700",
    门禁: "border-accent/40 bg-accent-soft text-accent",
    复核: "border-sky-500/30 bg-sky-50 text-sky-700",
    执行: "border-emerald-600/30 bg-emerald-50 text-emerald-700",
    任务动作: "border-line bg-paper text-ink-soft",
};

function badgeClass(badge: string): string {
    return BADGE_TONES[badge] ?? "border-line bg-paper text-ink-soft";
}
</script>

<template>
    <ul class="divide-y divide-line border border-line bg-white">
        <li v-for="row in rows" :key="row.key" class="px-5 py-3 text-[12px]">
            <div class="flex flex-wrap items-center gap-2">
                <span class="border px-1.5 py-0.5 text-[10.5px]" :class="badgeClass(row.badge)">{{ row.badge }}</span>
                <span class="min-w-0 flex-1 truncate text-ink">{{ row.title }}</span>
                <span class="shrink-0 text-[10.5px] text-ink-faint">{{ row.project }}</span>
            </div>
            <div class="mt-1 flex flex-wrap items-center gap-x-3 text-[10.5px] text-ink-faint">
                <span v-if="row.detail" class="min-w-0 flex-1 truncate">{{ row.detail }}</span>
                <span v-if="row.actor">{{ row.actor }}</span>
                <span class="shrink-0">{{ row.at }}</span>
            </div>
        </li>
    </ul>
</template>
