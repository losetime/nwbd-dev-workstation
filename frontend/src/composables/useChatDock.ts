/** 全局任务对话浮窗状态：打开的任务、当前选中、未读与轮询。 */
import { reactive } from "vue";

import {
    getTaskConversation,
    saveTaskChatArtifact,
    sendTaskChatMessage,
    type ChatMessage,
} from "@/@api/tasks";

export interface DockTask {
    id: string;
    name: string;
    messages: ChatMessage[];
    busy: boolean;
    unread: number;
    loading: boolean;
    error: string;
    saving: boolean;
    /** 是否已加载过消息；首次加载视为已读，不算未读。 */
    initialized: boolean;
}

interface DockState {
    open: boolean;
    tasks: DockTask[];
    active: string;
}

const STORAGE_KEY = "nwbd-chat-dock";

const state = reactive<DockState>({ open: false, tasks: [], active: "" });
let timer = 0;

function persist(): void {
    try {
        localStorage.setItem(
            STORAGE_KEY,
            JSON.stringify({
                open: state.open,
                active: state.active,
                tasks: state.tasks.map((t) => ({ id: t.id, name: t.name })),
            }),
        );
    } catch {
        // 忽略本地存储失败
    }
}

function findTask(id: string): DockTask | undefined {
    return state.tasks.find((t) => t.id === id);
}

function ensureTimer(): void {
    if (timer) return;
    timer = window.setInterval(() => {
        if (!state.tasks.length) return;
        for (const task of state.tasks) {
            if (!task.loading) void refreshTask(task.id);
        }
    }, state.open ? 3000 : 20000);
}

function resetTimer(): void {
    if (!timer) return;
    window.clearInterval(timer);
    timer = 0;
}

async function refreshTask(id: string): Promise<void> {
    const task = findTask(id);
    if (!task) return;
    task.loading = true;
    try {
        const data = await getTaskConversation(id);
        const firstLoad = !task.initialized;
        const prevCount = task.messages.length;
        task.messages = data.messages;
        task.busy = data.busy;
        task.error = "";
        if (!firstLoad && data.messages.length > prevCount) {
            const last = data.messages[data.messages.length - 1];
            if (last?.role === "assistant" && (state.active !== id || !state.open)) {
                task.unread += 1;
            }
        }
    } catch (err) {
        task.error = err instanceof Error ? err.message : "读取对话失败";
        // 任务被切回 agent、已删除或已完成时，从浮窗移除。
        if (task.error.includes("只有人机协同") || task.error.includes("只有人工执行") || task.error.includes("任务不存在")) {
            const index = state.tasks.findIndex((t) => t.id === id);
            if (index >= 0) state.tasks.splice(index, 1);
            if (state.active === id) state.active = state.tasks[0]?.id ?? "";
            if (!state.tasks.length) state.open = false;
            persist();
        }
    } finally {
        task.loading = false;
        task.initialized = true;
    }
}

export function useChatDock() {
    function restore(): void {
        try {
            const raw = localStorage.getItem(STORAGE_KEY);
            if (!raw) return;
            const saved = JSON.parse(raw) as { open?: boolean; active?: string; tasks?: { id: string; name: string }[] };
            state.open = saved.open === true;
            state.tasks = (saved.tasks ?? []).map((t) => ({
                id: t.id,
                name: t.name,
                messages: [],
                busy: false,
                unread: 0,
                loading: false,
                error: "",
                saving: false,
                initialized: false,
            }));
            state.active = saved.active && findTask(saved.active) ? saved.active : state.tasks[0]?.id ?? "";
            for (const task of state.tasks) void refreshTask(task.id);
            if (state.tasks.length) ensureTimer();
        } catch {
            // 忽略损坏的本地存储
        }
    }

    async function openTaskChat(id: string, name: string): Promise<void> {
        let task = findTask(id);
        if (!task) {
            task = {
                id, name, messages: [], busy: false, unread: 0,
                loading: false, error: "", saving: false, initialized: false,
            };
            state.tasks.push(task);
        }
        state.active = id;
        state.open = true;
        task.unread = 0;
        persist();
        await refreshTask(id);
        resetTimer();
        ensureTimer();
    }

    function closeTask(id: string): void {
        const index = state.tasks.findIndex((t) => t.id === id);
        if (index >= 0) state.tasks.splice(index, 1);
        if (state.active === id) state.active = state.tasks[0]?.id ?? "";
        if (!state.tasks.length) {
            state.open = false;
            resetTimer();
        }
        persist();
    }

    function setActive(id: string): void {
        state.active = id;
        const task = findTask(id);
        if (task) {
            task.unread = 0;
            task.error = "";
            void refreshTask(id);
        }
        persist();
    }

    function toggle(open = !state.open): void {
        state.open = open;
        persist();
        resetTimer();
        ensureTimer();
        const task = findTask(state.active);
        if (open && task) task.unread = 0;
    }

    async function sendMessage(id: string, content: string): Promise<void> {
        const task = findTask(id);
        if (!task) return;
        await sendTaskChatMessage(id, content);
        task.busy = true;
        await refreshTask(id);
        ensureTimer();
    }

    async function saveArtifact(id: string): Promise<void> {
        const task = findTask(id);
        if (!task) return;
        task.saving = true;
        try {
            await saveTaskChatArtifact(id);
            task.busy = true;
            await refreshTask(id);
            ensureTimer();
        } finally {
            task.saving = false;
        }
    }

    return {
        state,
        restore,
        openTaskChat,
        closeTask,
        setActive,
        toggle,
        sendMessage,
        saveArtifact,
        refreshTask,
    };
}
