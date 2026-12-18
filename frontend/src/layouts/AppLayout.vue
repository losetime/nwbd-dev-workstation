<script setup lang="ts">
/** 应用布局。调用时机：除登录页外的所有页面；左侧导航按界面权限过滤。 */
import { computed, onMounted, onUnmounted, ref, watch } from "vue";
import { RouterLink, RouterView, useRoute, useRouter } from "vue-router";
import ChatDock from "@/components/chat/ChatDock.vue";

import { getAuthConfig, listSwitchablePeople, switchUser, type SwitchablePerson } from "@/@api/switch-user";
import {
    listNotifications,
    markAllNotificationsRead,
    markNotificationRead,
    type NotificationItem,
} from "@/@api/notifications";
import { getTodoCount } from "@/@api/todos";
import { getOAReturnUrl } from "@/@api/oa";
import Modal from "@/components/ui/Modal.vue";
import ToastStack from "@/components/ui/ToastStack.vue";
import { useToast } from "@/composables/useToast";
import { useAuth } from "@/store/auth";

const auth = useAuth();
const toast = useToast();
const route = useRoute();
const router = useRouter();

const menuOpen = ref(false);
const switchUserEnabled = ref(false);
const switchablePeople = ref<SwitchablePerson[]>([]);
const switching = ref(false);
const oaReturning = ref(false);

const notifyOpen = ref(false);
const notifications = ref<NotificationItem[]>([]);
const unreadCount = ref(0);
let notifyTimer = 0;

const KIND_LABEL: Record<string, string> = {
    decision: "待确认",
    review: "复核",
    gate: "门禁",
    execution: "执行失败",
    overdue: "逾期",
    task_assigned: "新任务",
    task_rework: "返工",
    plan_archive: "归档",
    task_archive_success: "归档",
    system_todo: "待办",
    stage_skipped: "阶段跳过",
    skill_input: "技能输入",
    approval: "审批",
    plan_approval: "策划审批",
    plan_approval_failed: "策划审批未通过",
    procurement_approval: "采购审批",
    project_created: "项目创建",
    project_setup: "项目建立",
    task_transfer: "任务转派",
    task_template: "任务模板",
    issue: "问题提醒",
    risk: "风险提醒",
};

async function loadNotifications(): Promise<void> {
    if (!auth.user.value) {
        notifications.value = [];
        unreadCount.value = 0;
        return;
    }
    try {
        const data = await listNotifications();
        notifications.value = data.items;
        unreadCount.value = data.unread;
    } catch {
        // 通知失败不影响页面
    }
}

async function toggleNotifications(): Promise<void> {
    menuOpen.value = false;
    notifyOpen.value = !notifyOpen.value;
    if (notifyOpen.value) await loadNotifications();
}

async function openNotification(item: NotificationItem): Promise<void> {
    notifyOpen.value = false;
    if (!item.read_at) {
        try {
            await markNotificationRead(item.id);
        } catch {
            // 已读失败不阻塞跳转
        }
    }
    if (item.link) {
        await router.push(item.link);
    }
    await loadNotifications();
}

async function readAllNotifications(): Promise<void> {
    try {
        await markAllNotificationsRead();
    } catch {
        return;
    }
    await loadNotifications();
}

function fmtNotifyTime(value: string): string {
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

/** 我的待办数量（侧边栏徽章）。 */
const todoCount = ref(0);
let todoTimer = 0;

async function loadTodoCount(): Promise<void> {
    const canTodo = auth.oaEnabled()
        ? auth.hasCapability("todo-center", "VIEW")
        : auth.can("mytask");
    if (!canTodo) {
        todoCount.value = 0;
        return;
    }
    try {
        todoCount.value = (await getTodoCount()).total;
    } catch {
        // 徽章失败不影响页面
    }
}

function onTodosChanged(): void {
    void loadTodoCount();
}

watch(
    () => auth.user.value?.id,
    () => {
        void loadTodoCount();
        void loadNotifications();
    },
);
watch(
    () => route.path,
    () => {
        void loadTodoCount();
        void loadNotifications();
    },
);

const initials = computed(() => (auth.user.value?.name ?? "?").slice(0, 1));
const pageTitle = computed(() => (route.meta.title as string | undefined) ?? "工作台");
const jobLabel = computed(() => auth.user.value?.job_type || "成员");

const navItems = computed(() => {
    if (auth.oaEnabled()) {
        const entries = [
            { key: "project-board", label: "我的项目", to: "/" },
            { key: "todo-center", label: "我的待办", to: "/todos" },
            { key: "task-board", label: "我的任务", to: "/tasks" },
            { key: "resource-view", label: "资源视图", to: "/resources" },
            { key: "risk-board", label: "风险管理", to: "/risks" },
            { key: "change-board", label: "变更管理", to: "/changes" },
            { key: "help-center", label: "我要帮助", to: "/help" },
            { key: "agent-center", label: "智能体中心", to: "/agents" },
            { key: "admin-console", label: "系统管理", to: "/admin" },
        ];
        return entries.filter((item) => auth.hasCapability(item.key, "VIEW"));
    }
    const items = [
        { key: "myproj", label: "我的项目", to: "/" },
        { key: "mytask", label: "我的待办", to: "/todos" },
        { key: "mytask", label: "我的任务", to: "/tasks" },
        ...(["部门经理", "项目经理"].includes(auth.user.value?.job_type ?? "")
            ? [{ key: "mytask", label: "资源视图", to: "/resources" }]
            : []),
        { key: "myrisk", label: "风险管理", to: "/risks" },
        { key: "mychange", label: "变更管理", to: "/changes" },
        { key: "help", label: "我要帮助", to: "/help" },
    ];
    if (auth.can("sysadmin")) {
        items.push({ key: "sysadmin", label: "智能体中心", to: "/agents" });
        items.push({ key: "sysadmin", label: "系统管理", to: "/admin" });
    }
    return items.filter((item) => auth.can(item.key));
});

function isActive(to: string): boolean {
    if (to === "/") return route.path === "/" || route.path.startsWith("/projects");
    return route.path.startsWith(to);
}

async function logout(): Promise<void> {
    menuOpen.value = false;
    await auth.logout();
    await router.push({ name: "login" });
}

function goAccount(): void {
    menuOpen.value = false;
    void router.push({ name: "account" });
}

/** 回到总体：后端领取一次性反向票，浏览器原样跳转 targetUrl（不拼接参数）。 */
async function goOAReturn(): Promise<void> {
    if (oaReturning.value) return;
    menuOpen.value = false;
    oaReturning.value = true;
    try {
        const result = await getOAReturnUrl();
        window.location.href = result.targetUrl;
    } catch (err) {
        oaReturning.value = false;
        toast.error(err instanceof Error ? err.message : "获取回跳地址失败");
    }
}

function toggleMenu(): void {
    notifyOpen.value = false;
    menuOpen.value = !menuOpen.value;
}

onUnmounted(() => {
    if (todoTimer) window.clearInterval(todoTimer);
    if (notifyTimer) window.clearInterval(notifyTimer);
    window.removeEventListener("nwbd:todos-changed", onTodosChanged);
});

onMounted(() => {
    void auth.ensure();
    void loadSwitchOptions();
    void loadTodoCount();
    void loadNotifications();
    window.addEventListener("nwbd:todos-changed", onTodosChanged);
    todoTimer = window.setInterval(() => void loadTodoCount(), 60000);
    notifyTimer = window.setInterval(() => void loadNotifications(), 60000);
});

/** 读取「切换用户」开关与可切换人员（默认关闭）。 */
async function loadSwitchOptions(): Promise<void> {
    try {
        const cfg = await getAuthConfig();
        switchUserEnabled.value = Boolean(cfg.switchUser);
        if (switchUserEnabled.value) {
            switchablePeople.value = await listSwitchablePeople();
        }
    } catch {
        switchUserEnabled.value = false;
    }
}

/** 切换用户：换令牌后整页重载，确保路由与权限重新计算。 */
async function onSwitchRole(event: Event): Promise<void> {
    const select = event.target as HTMLSelectElement;
    const id = select.value;
    if (!id || switching.value) return;
    switching.value = true;
    try {
        const result = await switchUser(id);
        // 把新令牌写进本地，用户信息页可以直接复制给 agent 用；
        // 在 nwai 授权页切换用户时保留查询参数，避免丢失 redirect_uri。
        auth.setSession(result.user, result.token);
        window.location.assign(route.name === "nwai-authorize" ? route.fullPath : "/");
    } catch {
        switching.value = false;
        select.value = "";
    }
}
</script>

<template>
    <div class="min-h-screen bg-paper">
        <aside
            class="fixed inset-y-0 left-0 z-30 hidden w-[224px] flex-col bg-gradient-to-b from-[#12314e] to-[#0e2740] lg:flex"
        >
            <RouterLink to="/" class="flex h-16 items-center gap-2.5 border-b border-white/10 px-5">
                <span
                    class="flex h-8 w-8 items-center justify-center rounded-lg bg-gradient-to-br from-[#2e7cd6] to-[#5aa3ee] text-[15px] font-semibold text-white shadow-[0_4px_12px_rgba(46,124,214,0.4)]"
                >
                    N
                </span>
                <span class="text-[14px] leading-tight font-medium tracking-tight text-white">
                    研发Agent<br /><span class="text-[12.5px] font-normal text-[#bfd9f3]">项目管理</span>
                </span>
            </RouterLink>

            <nav class="flex-1 px-3 py-4">
                <p class="px-2 pb-2 text-[10px] tracking-[0.14em] text-[#7a93ad] uppercase">Workspace</p>
                <RouterLink
                    v-for="item in navItems"
                    :key="item.key"
                    :to="item.to"
                    class="nav-item"
                    :class="{ 'nav-item-active': isActive(item.to) }"
                >
                    <span class="min-w-0 flex-1 truncate">{{ item.label }}</span>
                    <span
                        v-if="item.to === '/todos' && todoCount > 0"
                        class="ml-auto rounded-full bg-danger px-1.5 py-0.5 text-[10px] leading-none font-semibold text-white"
                    >
                        {{ todoCount > 99 ? "99+" : todoCount }}
                    </span>
                </RouterLink>

            </nav>

            <div class="border-t border-white/10 px-5 py-3 text-[10.5px] leading-relaxed text-[#8fa8c2]">
                <div>
                    <span class="mr-1 inline-block h-1.5 w-1.5 rounded-full bg-[#3ec98a] align-middle"></span>
                    nwbd-dev-workstation · local
                </div>
            </div>
        </aside>

        <div class="lg:pl-[224px]">
            <header class="sticky top-0 z-20 border-b border-line bg-white">
                <div class="flex h-[64px] items-center gap-3 px-5 lg:px-6">
                    <RouterLink to="/" class="flex shrink-0 items-center gap-2 lg:hidden">
                        <span
                            class="flex h-7 w-7 items-center justify-center rounded-lg bg-gradient-to-br from-[#2e7cd6] to-[#5aa3ee] text-[13px] font-semibold text-white"
                        >
                            N
                        </span>
                    </RouterLink>

                    <h1 class="min-w-0 truncate text-[15px] font-semibold tracking-tight text-ink">{{ pageTitle }}</h1>

                    <div class="relative ml-auto shrink-0">
                        <select
                            v-if="switchUserEnabled"
                            class="field mr-2 !w-[150px] !py-1 !text-[11.5px]"
                            :disabled="switching"
                            @change="onSwitchRole"
                        >
                            <option value="">切换用户…</option>
                            <option v-for="p in switchablePeople" :key="p.id" :value="p.id">
                                {{ p.name }} · {{ p.job_type }}
                            </option>
                        </select>
                    </div>

                    <button
                        v-if="auth.user.value?.staffId"
                        class="shrink-0 rounded-md border border-line bg-white px-3 py-1.5 text-[12px] text-ink-soft transition hover:border-accent/40 hover:text-accent disabled:opacity-50"
                        type="button"
                        :disabled="oaReturning"
                        @click="goOAReturn"
                    >
                        {{ oaReturning ? "跳转中…" : "回到总体" }}
                    </button>

                    <div class="relative shrink-0">
                        <button
                            v-if="auth.user.value"
                            class="relative flex h-9 w-9 items-center justify-center rounded-lg border border-line bg-white text-ink-soft transition hover:border-accent/40 hover:text-accent"
                            type="button"
                            title="通知"
                            @click="toggleNotifications"
                        >
                            <svg
                                viewBox="0 0 24 24"
                                class="h-4 w-4"
                                fill="none"
                                stroke="currentColor"
                                stroke-width="1.6"
                                stroke-linecap="round"
                                stroke-linejoin="round"
                            >
                                <path d="M18 8a6 6 0 0 0-12 0c0 7-3 9-3 9h18s-3-2-3-9" />
                                <path d="M13.7 21a2 2 0 0 1-3.4 0" />
                            </svg>
                            <span
                                v-if="unreadCount > 0"
                                class="absolute -right-1.5 -top-1.5 min-w-[16px] rounded-full bg-danger px-1 text-center text-[10px] leading-4 text-white"
                            >
                                {{ unreadCount > 9 ? "9+" : unreadCount }}
                            </span>
                        </button>

                        <Modal :open="notifyOpen" title="通知" width="640px" @close="notifyOpen = false">
                            <div class="mb-1 flex justify-end">
                                <button
                                    class="text-[11px] text-ink-faint transition hover:text-ink"
                                    type="button"
                                    @click="readAllNotifications"
                                >
                                    全部已读
                                </button>
                            </div>
                            <ul class="max-h-[60vh] divide-y divide-line overflow-auto">
                                <li v-for="item in notifications" :key="item.id" class="rounded-md px-3 py-2.5 transition hover:bg-paper">
                                    <div class="flex items-start gap-2">
                                        <span class="mt-0.5 shrink-0 rounded border border-line bg-paper px-1 py-0.5 text-[9.5px] text-ink-faint">
                                            {{ KIND_LABEL[item.kind] || "通知" }}
                                        </span>
                                        <p
                                            class="min-w-0 flex-1 text-[12px] leading-5 break-words"
                                            :class="item.read_at ? 'text-ink-soft' : 'font-medium text-ink'"
                                        >
                                            {{ item.title }}
                                        </p>
                                        <span v-if="!item.read_at" class="mt-1.5 h-1.5 w-1.5 shrink-0 rounded-full bg-danger"></span>
                                    </div>
                                    <p v-if="item.body" class="mt-1 line-clamp-2 text-[10.5px] leading-relaxed text-ink-faint">
                                        {{ item.body }}
                                    </p>
                                    <div class="mt-1.5 flex items-center justify-between gap-2">
                                        <span class="text-[9.5px] text-ink-faint">{{ fmtNotifyTime(item.created_at) }}</span>
                                        <button
                                            class="btn-quiet !px-2 !py-0.5 text-[11px]"
                                            type="button"
                                            @click="openNotification(item)"
                                        >
                                            查看
                                        </button>
                                    </div>
                                </li>
                                <li v-if="!notifications.length" class="px-4 py-8 text-center text-[11.5px] text-ink-faint">
                                    没有新通知。
                                </li>
                            </ul>
                        </Modal>
                    </div>

                    <div class="relative shrink-0">
                        <RouterLink
                            v-if="!auth.user.value"
                            to="/login"
                            class="flex items-center gap-1.5 rounded-md border border-line bg-white px-3 py-1.5 text-[12px] text-ink-soft transition hover:border-accent/40 hover:text-accent"
                        >
                            登录
                        </RouterLink>

                        <template v-else>
                            <button
                                class="flex items-center gap-2 rounded-lg border border-line bg-white py-1 pl-1 pr-2 transition hover:border-accent/40 sm:pr-3"
                                type="button"
                                @click="toggleMenu"
                            >
                                <span
                                    class="flex h-7 w-7 items-center justify-center rounded-full bg-gradient-to-br from-[#3b7dc4] to-[#5aa3ee] text-[11px] font-semibold text-white"
                                >
                                    {{ initials }}
                                </span>
                                <span class="hidden text-left text-[12px] leading-tight text-ink-soft sm:block">
                                    <span class="block text-ink">{{ auth.user.value?.name }}</span>
                                    <span class="block text-[10.5px] text-ink-faint">{{ jobLabel }}</span>
                                </span>
                            </button>

                            <div
                                v-if="menuOpen"
                                class="absolute right-0 top-11 w-44 rounded-xl border border-line bg-white py-1 shadow-[0_12px_32px_rgba(18,49,78,0.14)]"
                            >
                                <div class="px-3 py-2 text-[11px] text-ink-faint">
                                    {{ auth.user.value?.dept || "未同步部门" }}
                                </div>
                                <button class="menu-item" type="button" @click="goAccount">用户信息</button>
                                <button
                                    v-if="auth.user.value?.staffId"
                                    class="menu-item"
                                    type="button"
                                    :disabled="oaReturning"
                                    @click="goOAReturn"
                                >
                                    回到总体
                                </button>
                                <button class="menu-item text-danger" type="button" @click="logout">退出登录</button>
                            </div>
                        </template>
                    </div>
                </div>
            </header>

            <main class="px-5 py-5 lg:px-6 lg:py-6">
                <RouterView />
            </main>
        </div>

        <div v-if="menuOpen" class="fixed inset-0 z-10" @click="menuOpen = false"></div>

        <ChatDock />
        <ToastStack />
    </div>
</template>
