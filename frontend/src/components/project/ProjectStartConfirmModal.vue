<script setup lang="ts">
/** 确认启动项目弹窗：展示当前项目配置摘要，并提醒启动后任务跳过将锁定。 */
import { computed, ref, watch } from "vue";

import { getExecutionConfig, type ProjectExecutionItem } from "@/@api/projects";
import Modal from "@/components/ui/Modal.vue";

const props = defineProps<{
    open: boolean;
    projectId: string;
    projectName?: string;
    busy?: boolean;
}>();
const emit = defineEmits<{ close: []; confirm: [] }>();

const loading = ref(false);
const error = ref("");
const items = ref<ProjectExecutionItem[]>([]);

const skippedItems = computed(() => items.value.filter((item) => item.skip));
const enabledCount = computed(() => items.value.filter((item) => !item.skip).length);
const stageCount = computed(() => {
    const names = new Set(items.value.map((item) => item.stage_name || "其他"));
    return names.size;
});

async function load(id: string): Promise<void> {
    loading.value = true;
    error.value = "";
    items.value = [];
    try {
        const data = await getExecutionConfig(id);
        items.value = data.items;
    } catch (err) {
        error.value = err instanceof Error ? err.message : "读取项目配置失败";
    } finally {
        loading.value = false;
    }
}

watch(
    () => [props.open, props.projectId] as const,
    ([open, id]) => {
        if (!open) return;
        if (id) void load(id);
    },
    { immediate: true },
);
</script>

<template>
    <Modal :open="open" title="确认启动项目" width="560px" @close="emit('close')">
        <div class="space-y-3">
            <p class="text-[12px] text-ink-soft">
                项目：<span class="text-ink">{{ projectName || "—" }}</span>
            </p>
            <p v-if="loading" class="text-[12px] text-ink-faint">正在读取项目配置…</p>
            <p v-else-if="error" class="rounded-md border border-danger/30 bg-danger-soft/60 px-3 py-2 text-[12px] text-danger">
                {{ error }}
            </p>
            <template v-else>
                <div class="grid grid-cols-3 gap-2">
                    <div class="rounded-md border border-line bg-paper/60 px-3 py-2">
                        <p class="text-[10.5px] text-ink-faint">阶段</p>
                        <p class="mt-0.5 font-display text-[18px] leading-none text-ink">{{ stageCount }}</p>
                    </div>
                    <div class="rounded-md border border-line bg-paper/60 px-3 py-2">
                        <p class="text-[10.5px] text-ink-faint">启用任务</p>
                        <p class="mt-0.5 font-display text-[18px] leading-none text-ink">{{ enabledCount }}</p>
                    </div>
                    <div class="rounded-md border border-line bg-paper/60 px-3 py-2">
                        <p class="text-[10.5px] text-ink-faint">跳过任务</p>
                        <p class="mt-0.5 font-display text-[18px] leading-none text-ink">{{ skippedItems.length }}</p>
                    </div>
                </div>
                <div class="rounded-md border border-line bg-paper/60 p-3">
                    <div class="flex items-center justify-between gap-2">
                        <p class="text-[11px] text-ink-faint">当前任务（共 {{ items.length }} 个）</p>
                        <p class="text-[10.5px] text-ink-faint">已跳过 {{ skippedItems.length }} 个</p>
                    </div>
                    <ul class="mt-1 max-h-64 space-y-1 overflow-y-auto text-[11.5px] text-ink-soft">
                        <li
                            v-for="item in items"
                            :key="`${item.stage_key}|${item.code}`"
                            class="flex items-start justify-between gap-2"
                        >
                            <span class="min-w-0" :class="item.skip ? 'text-ink-faint' : ''">
                                <span :class="item.skip ? 'line-through' : ''">
                                    {{ item.stage_name }} · {{ item.name }}
                                </span>
                                <span class="ml-1 font-mono text-[10px] text-ink-faint">{{ item.code }}</span>
                            </span>
                            <span
                                v-if="item.skip"
                                class="shrink-0 rounded border border-line px-1.5 py-0.5 text-[10px] text-ink-faint"
                            >
                                已跳过
                            </span>
                        </li>
                    </ul>
                </div>
                <div class="rounded-md border border-amber-500/40 bg-amber-50 px-3 py-2 text-[11.5px] leading-relaxed text-amber-800">
                    确认启动即视为已确认当前项目配置。启动后任务跳过配置将被锁定，后续不再允许修改；执行方式与负责人仍可调整。
                </div>
            </template>
        </div>
        <template #footer>
            <button class="btn-quiet" type="button" @click="emit('close')">取消</button>
            <button
                class="btn-solid"
                type="button"
                :disabled="loading || !!error || busy"
                @click="emit('confirm')"
            >
                {{ busy ? "启动中…" : "确认启动" }}
            </button>
        </template>
    </Modal>
</template>
