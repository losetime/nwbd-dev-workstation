/** 路由表。调用时机：应用启动时注册；除登录/SSO 入口外都要求已登录。 */

import { createRouter, createWebHistory } from "vue-router";

import { useAuth } from "@/store/auth";

const ProjectList = () => import("@/views/projects/ProjectList.vue");
const ProjectDetail = () => import("@/views/projects/ProjectDetail.vue");
const TodoList = () => import("@/views/todos/TodoList.vue");
const TaskBoard = () => import("@/views/tasks/TaskBoard.vue");
const TaskDetail = () => import("@/views/tasks/TaskDetail.vue");
const ResourceView = () => import("@/views/resources/ResourceView.vue");
const RiskList = () => import("@/views/risks/RiskList.vue");
const HelpList = () => import("@/views/help/HelpList.vue");
const ChangeList = () => import("@/views/changes/ChangeList.vue");
const AdminHome = () => import("@/views/admin/AdminHome.vue");
const Users = () => import("@/views/admin/Users.vue");
const TaskTypes = () => import("@/views/admin/TaskTypes.vue");
const AgentCenter = () => import("@/views/admin/AgentCenter.vue");
const Account = () => import("@/views/account/Account.vue");
const Login = () => import("@/views/login/Login.vue");
const SsoEntry = () => import("@/views/login/SsoEntry.vue");
const NwaiAuthorize = () => import("@/views/nwai/NwaiAuthorize.vue");

export const router = createRouter({
    history: createWebHistory(),
    routes: [
        // 总体正向 SSO 入口必须位于根路径（总体按 url_base + "/sso-entry?ticket=..." 跳转）
        { path: "/sso-entry", name: "sso-entry", component: SsoEntry, meta: { title: "总体免登", bare: true, public: true } },
        { path: "/", name: "projects", component: ProjectList, meta: { title: "我的项目", perm: "myproj", capability: "project-board" } },
        { path: "/projects/:id", name: "project-detail", component: ProjectDetail, meta: { title: "项目详情", perm: "myproj", capability: "project-board" } },
        { path: "/todos", name: "todos", component: TodoList, meta: { title: "我的待办", perm: "mytask", capability: "todo-center" } },
        { path: "/tasks", name: "tasks", component: TaskBoard, meta: { title: "我的任务", perm: "mytask", capability: "task-board" } },
        { path: "/tasks/:id", name: "task-detail", component: TaskDetail, meta: { title: "任务详情", perm: "mytask", capability: "task-board" } },
        { path: "/resources", name: "resources", component: ResourceView, meta: { title: "资源视图", perm: "mytask", resource: true, capability: "resource-view" } },
        { path: "/risks", name: "risks", component: RiskList, meta: { title: "风险管理", perm: "myrisk", capability: "risk-board" } },
        { path: "/help", name: "help", component: HelpList, meta: { title: "我要帮助", perm: "help", capability: "help-center" } },
        { path: "/changes", name: "changes", component: ChangeList, meta: { title: "变更管理", perm: "mychange", capability: "change-board" } },
        { path: "/agents", name: "agents", component: AgentCenter, meta: { title: "智能体中心", perm: "sysadmin", capability: "agent-center" } },
        {
            path: "/admin",
            component: AdminHome,
            redirect: "/admin/users",
            meta: { title: "系统管理", perm: "sysadmin", capability: "admin-console" },
            children: [
                { path: "users", name: "users", component: Users, meta: { title: "人员管理", perm: "sysadmin", capability: "admin-console" } },
                { path: "task-types", name: "task-types", component: TaskTypes, meta: { title: "任务类型", perm: "sysadmin", capability: "admin-console" } },
            ],
        },
        { path: "/account", name: "account", component: Account, meta: { title: "用户信息" } },
        { path: "/login", name: "login", component: Login, meta: { title: "登录", bare: true, public: true } },
        { path: "/nwai/authorize", name: "nwai-authorize", component: NwaiAuthorize, meta: { title: "授权 nwai" } },
        { path: "/:pathMatch(.*)*", redirect: "/" },
    ],
});

router.beforeEach(async (to) => {
    if (to.meta.public) return true;
    const auth = useAuth();
    await auth.ensure();
    if (!auth.user.value) {
        return { name: "login", query: to.fullPath === "/" ? {} : { redirect: to.fullPath } };
    }
    if (auth.oaEnabled()) {
        const capability = to.meta.capability as string | undefined;
        if (capability && !auth.hasCapability(capability, "VIEW")) {
            // 无该项目能力时退到账号页，避免重定向到同样不可见的首页造成循环
            if (capability !== "project-board" && auth.hasCapability("project-board", "VIEW")) {
                return { name: "projects" };
            }
            return to.name === "account" ? true : { name: "account" };
        }
        return true;
    }
    const perm = to.meta.perm as string | undefined;
    if (perm && !auth.can(perm)) {
        return { name: "projects" };
    }
    if (to.meta.resource && !["部门经理", "项目经理"].includes(auth.user.value?.job_type ?? "")) {
        return { name: "projects" };
    }
    return true;
});

router.afterEach((to) => {
    const title = (to.meta.title as string | undefined) ?? "工作台";
    document.title = `诺维研发管理 · ${title}`;
});
