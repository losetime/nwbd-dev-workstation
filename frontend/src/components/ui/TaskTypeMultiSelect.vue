<script setup lang="ts">
/** 任务类型多选。调用时机：任务类型管理里设置前置任务。 */
import { computed, onBeforeUnmount, onMounted, ref } from "vue";

const props = withDefaults(
    defineProps<{
        modelValue: string[];
        options: { code: string; name: string }[];
        placeholder?: string;
    }>(),
    { placeholder: "不设置" },
);

const emit = defineEmits<{ "update:modelValue": [string[]] }>();

const open = ref(false);
const query = ref("");
const root = ref<HTMLElement | null>(null);

const filtered = computed(() => {
    const q = query.value.trim().toLowerCase();
    if (!q) return props.options;
    return props.options.filter((o) => `${o.code}${o.name}`.toLowerCase().includes(q));
});

function isSelected(code: string): boolean {
    return props.modelValue.includes(code);
}

function label(code: string): string {
    const item = props.options.find((o) => o.code === code);
    return item ? `${item.code} ${item.name}` : code;
}

function toggle(code: string): void {
    if (isSelected(code)) {
        emit(
            "update:modelValue",
            props.modelValue.filter((c) => c !== code),
        );
        return;
    }
    emit("update:modelValue", [...props.modelValue, code]);
}

function close(): void {
    open.value = false;
    query.value = "";
}

function onDocClick(e: MouseEvent): void {
    if (!open.value) return;
    if (root.value && !root.value.contains(e.target as Node)) close();
}

onMounted(() => document.addEventListener("click", onDocClick));
onBeforeUnmount(() => document.removeEventListener("click", onDocClick));
</script>

<template>
    <div ref="root" class="relative">
        <button
            type="button"
            class="field flex min-h-[36px] flex-wrap items-center gap-1 text-left"
            @click="open = !open"
        >
            <span v-if="!modelValue.length" class="text-ink-faint">{{ placeholder }}</span>
            <span
                v-for="code in modelValue"
                :key="code"
                class="rounded border border-line bg-paper px-1.5 py-0.5 font-mono text-[10.5px] text-ink-soft"
            >
                {{ label(code) }}
            </span>
            <span class="ml-auto text-[10px] text-ink-faint">▾</span>
        </button>

        <div v-if="open" class="absolute z-30 mt-1 w-full rounded-lg border border-line bg-white shadow-[0_12px_32px_rgba(18,49,78,0.14)]">
            <input
                v-model="query"
                class="w-full border-b border-line px-2.5 py-1.5 text-[12px] outline-none"
                placeholder="搜索编号 / 名称…"
                type="text"
            />
            <div class="max-h-[220px] overflow-y-auto">
                <button
                    v-for="o in filtered"
                    :key="o.code"
                    class="flex w-full items-center gap-2 px-2.5 py-1.5 text-left text-[12px] hover:bg-paper"
                    :class="isSelected(o.code) ? 'text-ink' : 'text-ink-soft'"
                    type="button"
                    @click="toggle(o.code)"
                >
                    <span class="w-3 text-[11px] text-ink">{{ isSelected(o.code) ? "✓" : "" }}</span>
                    <span class="w-12 shrink-0 font-mono text-[10.5px] text-ink-faint">{{ o.code }}</span>
                    <span class="min-w-0 flex-1 truncate">{{ o.name }}</span>
                </button>
                <p v-if="!filtered.length" class="px-2.5 py-2 text-[11.5px] text-ink-faint">没有匹配的任务类型</p>
            </div>
        </div>
    </div>
</template>
