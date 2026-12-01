<script setup lang="ts">
/** 全局任务对话：系统统一对话框样式，多个任务左右排列，关闭后后台继续。 */
import { computed, nextTick, onMounted, ref, watch } from "vue";

import MarkdownBody from "@/components/chat/MarkdownBody.vue";
import Modal from "@/components/ui/Modal.vue";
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

function onComposerKeydown(event: KeyboardEvent): void {
    if (event.key !== "Enter" || event.shiftKey) return;
    if (event.isComposing || event.keyCode === 229) return;
    event.preventDefault();
    void send();
}

function fmtTime(value: string): string {
    const d = new Date(value);
    if (Number.isNaN(d.getTime())) return "";
    return d.toLocaleString("zh-CN", {
        month: "2-digit", day: "2-digit", hour: "2-digit", minute: "2-digit", hour12: false,
    });
}

onMounted(() => {
    dock.restore();
});
</script>

<template>
    <div>
        <Modal
            :open="dock.state.open"
            title="与 Agent 对话"
            width="min(1200px, 94vw)"
            body-class="p-0"
            @close="dock.toggle(false)"
        >
            <div class="flex h-[min(620px,calc(100vh-12rem))] max-sm:h-[calc(100vh-9rem)] max-sm:flex-col">
                <!-- 左：任务列表 -->
                <aside class="w-[208px] shrink-0 overflow-y-auto border-r border-line bg-paper max-sm:h-[96px] max-sm:w-full max-sm:border-b max-sm:border-r-0">
                    <ul>
                        <li v-for="task in dock.state.tasks" :key="task.id">
                            <div
                                class="flex h-11 cursor-pointer items-center gap-1 border-l-2 px-3 text-[13px]"
                                :class="task.id === dock.state.active
                                    ? 'border-accent bg-white text-ink'
                                    : 'border-transparent text-ink-soft hover:bg-white/70'"
                                @click="select(task.id)"
                            >
                                <span class="min-w-0 flex-1 truncate">{{ task.name }}</span>
                                <span v-if="task.busy" class="shrink-0 text-[10px] text-amber-700" title="执行中">●</span>
                                <span
                                    v-else-if="task.unread"
                                    class="rounded shrink-0 border border-danger/40 bg-danger-soft px-1 text-[10px] text-danger"
                                >{{ task.unread }}</span>
                                <button
                                    class="shrink-0 text-[13px] leading-none text-ink-faint hover:text-accent"
                                    type="button"
                                    title="关闭"
                                    @click.stop="close(task.id)"
                                >×</button>
                            </div>
                        </li>
                    </ul>
                    <p v-if="!dock.state.tasks.length" class="px-3 py-4 text-[11.5px] leading-6 text-ink-faint">
                        在任务详情点「对话」把任务加进来
                    </p>
                </aside>

                <!-- 右：对话 -->
                <div v-if="activeTask" class="flex min-w-0 flex-1 flex-col">
                    <div class="flex h-11 items-center gap-3 border-b border-line px-4">
                        <span class="min-w-0 flex-1 truncate text-[13px] text-ink">{{ activeTask.name }}</span>
                        <button
                            class="btn-quiet shrink-0 !py-1 text-[11.5px]"
                            type="button"
                            :disabled="activeTask.busy || activeTask.saving"
                            @click="save"
                        >
                            {{ activeTask.saving ? "提交中…" : "保存为产出" }}
                        </button>
                    </div>

                    <div ref="scroller" class="min-h-0 flex-1 space-y-3 overflow-y-auto px-4 py-3">
                        <p v-if="activeTask.error" class="rounded-md border border-danger/30 bg-danger-soft/60 px-3 py-2 text-[12px] text-danger">
                            {{ activeTask.error }}
                        </p>

                        <div
                            v-for="msg in activeTask.messages"
                            :key="msg.id"
                            :class="msg.role === 'user' ? 'ml-auto w-fit max-w-[78%]' : 'max-w-[86%]'"
                        >
                            <div v-if="msg.role === 'user'" class="mb-1 flex items-center justify-end gap-2 text-[10px] text-ink-faint">
                                <span class="role-tag role-tag-user">{{ msg.created_by || '我' }}</span>
                                <span>{{ fmtTime(msg.created_at) }}</span>
                            </div>
                            <div v-else class="mb-1 flex items-center gap-2 text-[10px] text-ink-faint">
                                <span class="role-tag role-tag-agent">Agent</span>
                                <span v-if="msg.source === 'execution'" class="text-ink-faint">执行记录</span>
                                <span v-if="msg.job_status === '失败'" class="text-danger">失败：{{ msg.job_error }}</span>
                                <span>{{ fmtTime(msg.created_at) }}</span>
                            </div>

                            <div
                                v-if="msg.role === 'user'"
                                class="rounded-lg border border-line bg-paper px-3 py-2 text-[13px] leading-6 whitespace-pre-wrap text-ink"
                            >{{ msg.content }}</div>
                            <MarkdownBody v-else class="px-0.5" :content="msg.content" />
                        </div>

                        <div v-if="activeTask.busy" class="max-w-[86%]">
                            <div class="mb-1 text-[10px] text-ink-faint">agent</div>
                            <div class="typing-dots"><span></span><span></span><span></span></div>
                        </div>

                        <p v-if="!activeTask.messages.length && !activeTask.busy" class="py-16 text-center text-[12px] leading-6 text-ink-faint">
                            还没有对话，可以先问 agent 当前产出到哪一步。
                        </p>
                    </div>

                    <div class="border-t border-line px-4 py-3">

                        <div class="flex items-end gap-2">
                            <textarea
                                v-model="input"
                                class="field !text-[13px]"
                                rows="2"
                                placeholder="例如：把第 3 章的性能指标补全"
                                :disabled="activeTask.busy || sending"
                                @keydown="onComposerKeydown"
                            ></textarea>
                            <button
                                class="btn-solid shrink-0 !py-1.5 text-[12.5px]"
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
        </Modal>

        <button
            class="fixed bottom-5 right-5 z-40 flex h-11 w-11 items-center justify-center rounded-full bg-accent text-white shadow-[0_8px_24px_rgba(31,104,180,0.4)] transition-colors hover:bg-[#1a5a9c]"
            type="button"
            :title="dock.state.open ? '打开任务对话' : '打开任务对话'"
            aria-label="打开任务对话"
            @click="dock.toggle()"
        >
            <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="square" aria-hidden="true">
                <path d="M21 12a7 7 0 0 1-7 7H8l-4 3v-4.5A7 7 0 0 1 3 12a7 7 0 0 1 7-7h4a7 7 0 0 1 7 7Z" />
                <path d="M8 11h8M8 14.5h5" />
            </svg>
            <span
                v-if="unreadTotal && !dock.state.open"
                class="absolute -right-1.5 -top-1.5 min-w-[18px] rounded-full border border-white bg-danger px-1 text-center text-[10px] leading-[16px] text-white"
            >{{ unreadTotal > 9 ? "9+" : unreadTotal }}</span>
        </button>
    </div>
</template>
<style scoped>
.role-tag {
    padding: 1px 6px;
    line-height: 16px;
    border-radius: 4px;
}

.role-tag-user {
    border: 1px solid rgb(125 211 252 / 0.8);
    background: #f0f9ff;
    color: #0369a1;
}

.role-tag-agent {
    border: 1px solid var(--color-ink);
    background: var(--color-ink);
    color: #ffffff;
}

.typing-dots {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    border: 1px solid var(--color-line);
    background: var(--color-paper);
    border-radius: 10px;
    padding: 9px 12px;
}

.typing-dots span {
    width: 6px;
    height: 6px;
    background: var(--color-ink-soft);
    animation: typing-bounce 1.2s infinite ease-in-out;
}

.typing-dots span:nth-child(2) {
    animation-delay: 0.15s;
}

.typing-dots span:nth-child(3) {
    animation-delay: 0.3s;
}

@keyframes typing-bounce {
    0%, 60%, 100% { opacity: 0.35; transform: translateY(0); }
    30% { opacity: 1; transform: translateY(-2px); }
}
</style>