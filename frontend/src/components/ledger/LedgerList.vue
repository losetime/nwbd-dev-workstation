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

</script>

<template>
    <ul class="rounded-lg divide-y divide-line border border-line bg-white">
        <li v-for="row in rows" :key="row.key" class="px-5 py-3 text-[12px]">
            <div class="flex flex-wrap items-center gap-2">
                <span class="rounded border border-line bg-paper px-1.5 py-0.5 text-[10.5px] text-ink-soft">{{ row.badge }}</span>
                <span class="min-w-0 flex-1 truncate text-ink">{{ row.title }}</span>
                <span class="shrink-0 text-[10.5px] text-ink-faint">{{ row.project }}</span>
            </div>
            <p v-if="row.detail" class="mt-1 truncate text-[10.5px] text-ink-faint" :title="row.detail">{{ row.detail }}</p>
            <div class="mt-1 flex flex-wrap items-center gap-x-3 text-[10.5px] text-ink-faint">
                <span v-if="row.actor">{{ row.actor }}</span>
                <span class="shrink-0">{{ row.at }}</span>
            </div>
        </li>
    </ul>
</template>