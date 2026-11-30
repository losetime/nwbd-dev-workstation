<script setup lang="ts">
/** 全局任务对话浮窗：右下角入口，多个任务左右排列，收起后后台继续。 */
import { computed, nextTick, onMounted, ref, watch } from "vue";

import { useChatDock } from "@/composables/useChatDock";
import { useToast } from "@/composables/useToast";

const dock = useChatDock();
const toast = useToast();
const input = ref("");
const sending = ref(false);
const scroller = ref<HTMLDivElement | null>(null);

const activeTask = computed(() => dock.state.tasks.find((t) => t.id === dock.state.active) ?? null);
const unreadTotal = computed(() => dock.state.tasks.reduce((sum, t) => sum + t.unread, 0));

watch(
    () => activeTask.value?.messages.length,
    async () => {
        await nextTick();
        if (scroller.value) scroller.value.scrollTop = scroller.value.scrollHeight;
    },
);

function select(id: string): void {
    dock.setActive(id);
}

function close(id: string): void {
    dock.closeTask(id);
}

async function send(): Promise<void> {
    const task = activeTask.value;
    const content = input.value.trim();
    if (!task || !content || sending.value || task.busy) return;
    sending.value = true;
    try {
        await dock.sendMessage(task.id, content);
        input.value = "";
    } catch (err) {
        toast.error(err instanceof Error ? err.message : "发送失败");
    } finally {
        sending.value = false;
    }
}

async function save(): Promise<void> {
    const task = activeTask.value;
    if (!task || task.saving || task.busy) return;
    try {
        await dock.saveArtifact(task.id);
        toast.success("已提交保存，完成后在任务产出里查看");
    } catch (err) {
        toast.error(err instanceof Error ? err.message : "保存失败");
    }
}

onMounted(() => {
    dock.restore();
});
</script>

<template>
    <div class="fixed bottom-4 right-4 z-50 flex flex-col items-end gap-2">
        <div
            v-if="dock.state.open"
            class="flex h-[520px] w-[760px] max-w-[calc(100vw-2rem)] flex-col border border-line bg-white shadow-[0_16px_48px_rgba(18,19,22,0.18)] max-sm:h-[calc(100vh-6rem)] max-sm:w-[calc(100vw-2rem)]"
        >
            <header class="flex items-center justify-between border-b border-line px-4 py-2">
                <h3 class="font-display text-[14px] text-ink">与 agent 对话</h3>
                <button class="text-[12px] text-ink-faint hover:text-ink" type="button" @click="dock.toggle(false)">
                    收起
                </button>
            </header>

            <div class="flex min-h-0 flex-1 max-sm:flex-col">
                <!-- 左：任务列表 -->
                <aside class="w-[196px] shrink-0 overflow-y-auto border-r border-line bg-paper max-sm:h-[88px] max-sm:w-full max-sm:border-b max-sm:border-r-0">
                    <ul class="divide-y divide-line">
                        <li v-for="task in dock.state.tasks" :key="task.id">
                            <div
                                class="flex cursor-pointer items-start gap-1 px-3 py-2 text-[12px]"
                                :class="task.id === dock.state.active ? 'bg-white text-ink' : 'text-ink-soft hover:bg-white/60'"
                                @click="select(task.id)"
                            >
                                <span class="min-w-0 flex-1 truncate">{{ task.name }}</span>
                                <span
                                    v-if="task.busy"
                                    class="shrink-0 text-[10px] text-amber-700"
                                    title="执行中"
                                >●</span>
                                <span
                                    v-else-if="task.unread"
                                    class="shrink-0 border border-accent/40 bg-accent-soft px-1 text-[10px] text-accent"
                                >{{ task.unread }}</span>
                                <button
                                    class="shrink-0 text-[12px] leading-none text-ink-faint hover:text-accent"
                                    type="button"
                                    title="关闭"
                                    @click.stop="close(task.id)"
                                >×</button>
                            </div>
                        </li>
                    </ul>
                    <p v-if="!dock.state.tasks.length" class="px-3 py-4 text-[11px] text-ink-faint">
                        在任务详情点「对话」把任务加进来
                    </p>
                </aside>

                <!-- 右：对话内容 -->
                <div v-if="activeTask" class="flex min-w-0 flex-1 flex-col">
                    <div class="flex items-center gap-2 border-b border-line px-3 py-2">
                        <span class="min-w-0 flex-1 truncate text-[12.5px] text-ink">{{ activeTask.name }}</span>
                        <button
                            class="btn-quiet !py-1 text-[11px]"
                            type="button"
                            :disabled="activeTask.busy || activeTask.saving"
                            @click="save"
                        >
                            {{ activeTask.saving ? "提交中…" : "保存为产出" }}
                        </button>
                    </div>

                    <div ref="scroller" class="min-h-0 flex-1 space-y-2 overflow-y-auto bg-paper px-3 py-2">
                        <p v-if="activeTask.error" class="border border-accent/30 bg-accent-soft/60 px-2 py-1 text-[11.5px] text-accent">
                            {{ activeTask.error }}
                        </p>
                        <div
                            v-for="msg in activeTask.messages"
                            :key="msg.id"
                            class="px-2 py-1.5 text-[12px] leading-6"
                            :class="msg.role === 'user' ? 'border-l-2 border-accent bg-white' : 'bg-white/70'"
                        >
                            <div class="mb-0.5 flex items-center gap-2 text-[10px] text-ink-faint">
                                <span>{{ msg.role === "user" ? "我" : "agent" }}</span>
                                <span v-if="msg.source === 'execution'" class="border border-line bg-paper px-1 py-0.5">执行记录</span>
                                <span v-if="msg.job_status === '运行中'" class="text-amber-700">执行中…</span>
                                <span v-else-if="msg.job_status === '排队'" class="text-amber-700">排队中…</span>
                                <span v-else-if="msg.job_status === '失败'" class="text-accent">失败：{{ msg.job_error }}</span>
                            </div>
                            <p class="whitespace-pre-wrap text-ink-soft">{{ msg.content }}</p>
                        </div>
                        <p v-if="!activeTask.messages.length" class="py-10 text-center text-[11.5px] text-ink-faint">
                            还没有对话，可以先问 agent 当前产出到哪一步。
                        </p>
                    </div>

                    <div class="border-t border-line px-3 py-2">
                        <p v-if="activeTask.busy" class="mb-1 text-[11px] text-amber-700">agent 正在执行，完成后自动刷新。</p>
                        <div class="flex items-end gap-2">
                            <textarea
                                v-model="input"
                                class="field !text-[12px]"
                                rows="2"
                                placeholder="例如：把第 3 章的性能指标补全"
                                :disabled="activeTask.busy || sending"
                                @keydown.ctrl.enter.prevent="send"
                            ></textarea>
                            <button
                                class="btn-solid shrink-0 !py-1.5 text-[12px]"
                                type="button"
                                :disabled="activeTask.busy || sending || !input.trim()"
                                @click="send"
                            >
                                {{ sending ? "发送中…" : "发送" }}
                            </button>
                        </div>
                    </div>
                </div>
                <div v-else class="flex flex-1 items-center justify-center text-[12px] text-ink-faint">
                    左侧选一个任务开始对话
                </div>
            </div>
        </div>

        <button
            class="relative flex h-11 w-11 items-center justify-center border border-line bg-white text-[12px] text-ink shadow-[0_8px_24px_rgba(18,19,22,0.16)] hover:border-ink/30"
            type="button"
            :title="dock.state.open ? '收起对话' : '打开任务对话'"
            @click="dock.toggle()"
        >
            对话
            <span
                v-if="unreadTotal && !dock.state.open"
                class="absolute -right-1.5 -top-1.5 min-w-[18px] border border-accent bg-accent px-1 text-center text-[10px] leading-[16px] text-white"
            >{{ unreadTotal > 9 ? "9+" : unreadTotal }}</span>
        </button>
    </div>
</template>
