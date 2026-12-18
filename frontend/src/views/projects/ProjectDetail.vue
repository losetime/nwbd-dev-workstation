<script setup lang="ts">
/** 项目详情。调用时机：从项目卡片进入；含 P2 的项目编辑、状态、项目经理、节点计划、任务、成员操作。 */
import { computed, nextTick, onMounted, onUnmounted, ref } from "vue";
import { useRoute, useRouter } from "vue-router";

import {
    createRisk,
    createTask,
    decideProjectDecision,
    deleteProject,
    getProject,
    getProjectFileDir,
    listPersonnelCandidates,
    projectContractURL,
    projectPlanURL,
    projectPlanPreviewURL,
    rebuildProjectDir,
    proposeProjectStart,
    saveMilestonePlan,
    saveProjectPersonnel,
    updateMilestone,
    updateProject,
    updateProjectStatus,
    updateRisk,
    updateRiskFlag,
    type GateInfo,
    type Milestone,
    type PersonnelCandidate,
    type ProjectDetail,
    type ProjectFileDir,
    type Risk,
    type Task,
} from "@/@api/projects";
import type { DecisionItem } from "@/@api/agents";
import { listSkills, listTaskTypes, type SkillItem, type TaskTypeOption } from "@/@api/tasks";
import {
    getExecutionConfig,
    saveExecutionConfig,
    type ProjectExecutionItem,
    type ProjectExecutionMember,
} from "@/@api/projects";
import { listContractApprovals, type ContractApproval } from "@/@api/approvals";
import { listProjectChanges, type ChangeRecord } from "@/@api/changes";
import ChangeCreateModal from "@/components/change/ChangeCreateModal.vue";
import ChangeDetailModal from "@/components/change/ChangeDetailModal.vue";
import ProjectStartConfirmModal from "@/components/project/ProjectStartConfirmModal.vue";
import RiskFormFields from "@/components/risk/RiskFormFields.vue";
import { emptyRiskForm, type RiskFormModel } from "@/components/risk/types";
import TaskFormFields from "@/components/task/TaskFormFields.vue";
import FilePreview from "@/components/file/FilePreview.vue";
import { PROJECT_PLAN_CODE, emptyTaskForm, type TaskFormModel } from "@/components/task/types";
import ConfirmDialog from "@/components/ui/ConfirmDialog.vue";
import Modal from "@/components/ui/Modal.vue";
import { useCapabilities } from "@/composables/useCapabilities";
import { useToast } from "@/composables/useToast";
import { useAuth } from "@/store/auth";
import { PROJECT_ROLES, PROJECT_STATUSES, RISK_FLAGS, fmtDate, fmtWan, riskTone, statusTone } from "@/utils/project";

const route = useRoute();
const router = useRouter();
const auth = useAuth();

const toast = useToast();
const loading = ref(true);
const error = ref("");
const detail = ref<ProjectDetail | null>(null);

const modal = ref("");
const saving = ref(false);
const deciding = ref("");
const modalError = ref("");
const planPreviewOpen = ref(false);
const planPreviewEndpoint = ref("");

const fileDir = ref<ProjectFileDir | null>(null);
const rebuildingDir = ref(false);

const project = computed(() => detail.value?.project ?? null);
const canManage = computed(() => detail.value?.can_manage === true);
const { has: hasCap } = useCapabilities();
const hasPendingStart = computed(
    () => (detail.value?.pending_decisions ?? []).some((d) => d.action === "project.start"),
);
const canRebuildDir = computed(() => auth.can("sysadmin") && !!project.value?.contract_instance_id);
const isBoss = computed(() => {
    const u = auth.user.value;
    return u?.job_type === "部门经理";
});

const projectId = computed(() => String(route.params.id));
const projectStarted = ref(false);

async function load(): Promise<void> {
    loading.value = true;
    error.value = "";
    try {
        const [projectDetail, dir, changeList, execCfg] = await Promise.all([
            getProject(projectId.value),
            getProjectFileDir(projectId.value).catch(() => null),
            listProjectChanges(projectId.value).catch(() => []),
            getExecutionConfig(projectId.value).catch(() => null),
        ]);
        detail.value = projectDetail;
        fileDir.value = dir;
        changes.value = changeList;
        if (execCfg) {
            execItems.value = execCfg.items;
            execMembers.value = execCfg.members;
            skipLocked.value = execCfg.skip_locked;
            projectStarted.value = execCfg.started;
        }
    } catch (err) {
        error.value = err instanceof Error ? err.message : "加载失败";
    } finally {
        loading.value = false;
    }
    // 从「风险管理」页跳过来时定位到 ④ 区块（等 loading 结束、区块渲染完）
    if (route.query.focus === "risk") {
        await nextTick();
        document.getElementById("risk-section")?.scrollIntoView({ behavior: "smooth", block: "start" });
    }
    // 从「任务缺少负责人」待办跳过来时，直接打开项目人员弹窗。
    if (route.query.focus === "personnel" && isBoss.value) {
        await nextTick();
        await openPersonnel();
        const query = { ...route.query };
        delete query.focus;
        void router.replace({ query });
    }
}

/** 文件目录状态文案。 */
function fileDirText(status: string): string {
    switch (status) {
        case "ready":
            return "已就绪";
        case "creating":
            return "创建中";
        case "failed":
            return "创建失败";
        default:
            return "未创建";
    }
}

/** 文件目录状态配色。 */
function fileDirTone(status: string): string {
    switch (status) {
        case "ready":
            return "border-emerald-500/40 bg-emerald-50 text-emerald-700";
        case "failed":
            return "border-rose-500/40 bg-rose-50 text-rose-700";
        case "creating":
            return "border-amber-500/40 bg-amber-50 text-amber-700";
        default:
            return "border-line text-ink-faint";
    }
}

/** 按合同审批实例补建/修复 Nextcloud 项目目录。 */
async function rebuildDir(): Promise<void> {
    const instance = project.value?.contract_instance_id ?? "";
    if (!instance || rebuildingDir.value) return;
    rebuildingDir.value = true;
    try {
        const result = await rebuildProjectDir(instance);
        fileDir.value = result.file_dir;
        toast.success("项目目录已补建");
    } catch (err) {
        toast.error(err instanceof Error ? err.message : "补建目录失败");
    } finally {
        rebuildingDir.value = false;
    }
}

const execItems = ref<ProjectExecutionItem[]>([]);
const execMembers = ref<ProjectExecutionMember[]>([]);
const execLoading = ref(false);
const execSaving = ref(false);
const skipLocked = ref(false);
const showSkipped = ref(false);
const skippedCount = computed(() => execItems.value.filter((item) => item.skip).length);

const execGroups = computed(() => {
    const out: { name: string; items: ProjectExecutionItem[] }[] = [];
    for (const item of execItems.value) {
        if (!showSkipped.value && item.skip) continue;
        let group = out.find((g) => g.name === item.stage_name);
        if (!group) {
            group = { name: item.stage_name || "其他", items: [] };
            out.push(group);
        }
        group.items.push(item);
    }
    return out;
});

async function openExecConfig(): Promise<void> {
    modal.value = "exec";
    modalError.value = "";
    showSkipped.value = false;
    execLoading.value = true;
    try {
        const data = await getExecutionConfig(projectId.value);
        execItems.value = data.items;
        execMembers.value = data.members;
        skipLocked.value = data.skip_locked;
        projectStarted.value = data.started;
    } catch (err) {
        modalError.value = err instanceof Error ? err.message : "读取项目配置失败";
    } finally {
        execLoading.value = false;
    }
}

async function saveExecConfig(): Promise<void> {
    if (execSaving.value) return;
    execSaving.value = true;
    try {
        await saveExecutionConfig(
            projectId.value,
            execItems.value.map((item) => ({
                code: item.code,
                stage_key: item.stage_key,
                mode: item.mode,
                owner_id: item.owner_id,
                skip: item.skip,
            })),
        );
        toast.success(skipLocked.value ? "项目配置已保存（任务跳过已锁定）" : "项目配置已保存，只影响新建任务");
        closeModal();
    } catch (err) {
        modalError.value = err instanceof Error ? err.message : "保存失败";
    } finally {
        execSaving.value = false;
    }
}
function closeModal(): void {
    modal.value = "";
    modalError.value = "";
    saving.value = false;
}

interface DecisionDraft {
    name: string;
    task_type_code?: string;
    estimate_hours?: number;
}

function decisionDrafts(d: DecisionItem): DecisionDraft[] {
    const raw = d.payload?.tasks;
    if (!Array.isArray(raw)) return [];
    return raw
        .filter((t): t is DecisionDraft => !!t && typeof t === "object" && typeof (t as DecisionDraft).name === "string")
        .slice(0, 12);
}

interface ProcurementSummary {
    items?: number;
    amount?: string;
    link?: string;
}

function procurementSummary(d: DecisionItem): ProcurementSummary {
    return (d.payload ?? {}) as ProcurementSummary;
}

function decisionRiskTone(level: string): string {
    if (level === "L1") return "border-emerald-600/30 bg-emerald-50 text-emerald-700";
    if (level === "L2") return "border-amber-500/40 bg-amber-50 text-amber-700";
    return "border-danger/40 bg-danger-soft text-danger";
}

/** 当前用户能否确认这条提议（L3 只有部门经理）。 */
function canDecideDecision(d: DecisionItem): boolean {
    if (!canManage.value) return false;
    if (d.risk_level === "L3") return isBoss.value;
    return true;
}

/** 重新提交启动确认（项目被拒绝后停在未开始）。 */
const startingProject = ref(false);
async function resubmitProjectStart(): Promise<void> {
    if (startingProject.value) return;
    startingProject.value = true;
    try {
        await proposeProjectStart(projectId.value);
        toast.success("已提交启动确认，等待部门经理批准");
        await load();
    } catch (err) {
        toast.error(err instanceof Error ? err.message : "提交失败");
    } finally {
        startingProject.value = false;
    }
}

async function decideStage(d: DecisionItem, status: "已批准" | "已拒绝"): Promise<boolean> {
    if (deciding.value) return false;
    deciding.value = d.id;
    try {
        await decideProjectDecision(projectId.value, d.id, status);
        toast.success(status === "已批准" ? "已批准，后台执行中" : "已拒绝");
        await load();
        if (status === "已批准") {
            setTimeout(() => void load(), 3000);
        }
        return true;
    } catch (err) {
        toast.error(err instanceof Error ? err.message : "操作失败");
        return false;
    } finally {
        deciding.value = "";
    }
}

const startConfirmDecision = ref<DecisionItem | null>(null);
const startConfirmBusy = ref(false);

/** 点击待确认提议的「确认」：项目启动先弹二次确认框。 */
function openDecisionConfirm(d: DecisionItem): void {
    if (d.action === "project.start") {
        startConfirmDecision.value = d;
        return;
    }
    void decideStage(d, "已批准");
}

async function confirmProjectStart(): Promise<void> {
    const d = startConfirmDecision.value;
    if (!d || startConfirmBusy.value) return;
    startConfirmBusy.value = true;
    try {
        const ok = await decideStage(d, "已批准");
        if (ok) startConfirmDecision.value = null;
    } finally {
        startConfirmBusy.value = false;
    }
}

/** 统一执行一次写操作：成功则关弹窗、刷新详情。 */
async function run(action: () => Promise<unknown>, successText: string): Promise<void> {
    saving.value = true;
    modalError.value = "";
    try {
        await action();
        toast.success(successText);
        closeModal();
        await load();
    } catch (err) {
        modalError.value = err instanceof Error ? err.message : "操作失败";
    } finally {
        saving.value = false;
    }
}

// ---------- 编辑信息 ----------
const info = ref({
    name: "",
    customer: "",
    contract_amount: "",
    plan_start: "",
    plan_end: "",
    budget: "",
    labor_budget: "",
    labor_rate: "",
    remark: "",
});
const infoInitial = ref({ ...info.value });

function openInfo(): void {
    const p = project.value;
    if (!p) return;
    info.value = {
        name: p.name,
        customer: p.customer || "",
        contract_amount: p.contract_amount === null ? "" : String(p.contract_amount),
        plan_start: fmtDate(p.plan_start),
        plan_end: fmtDate(p.plan_end),
        budget: p.budget === null ? "" : String(p.budget),
        labor_budget: p.labor_budget === null ? "" : String(p.labor_budget),
        labor_rate: p.labor_rate === null ? "" : String(p.labor_rate),
        remark: p.remark || "",
    };
    infoInitial.value = { ...info.value };
    modal.value = "info";
}

async function saveInfo(): Promise<void> {
    const payload: Record<string, string | number> = {};
    const keys = ["name", "customer", "contract_amount", "plan_start", "plan_end", "budget", "labor_budget", "labor_rate", "remark"] as const;
    for (const key of keys) {
        if (info.value[key] === infoInitial.value[key]) continue;
        const raw = info.value[key].trim();
        if (key === "name" && !raw) {
            modalError.value = "项目名称不能为空";
            return;
        }
        if (key === "name" || key === "customer" || key === "remark") {
            payload[key] = raw;
        } else if (key === "plan_start" || key === "plan_end") {
            if (raw) payload[key] = raw;
        } else if (raw !== "") {
            payload[key] = Number(raw);
        }
    }
    if (!Object.keys(payload).length) {
        modalError.value = "没有修改任何内容";
        return;
    }
    await run(() => updateProject(projectId.value, payload), "项目信息已更新");
}

const statusValue = ref("");
const riskValue = ref("");

function openStatus(): void {
    statusValue.value = project.value?.status || "未开始";
    modal.value = "status";
}

function openRisk(): void {
    riskValue.value = project.value?.risk_flag || "";
    modal.value = "risk";
}

// ---------- 节点计划 ----------
interface PlanRow {
    id: string;
    stage: string;
    name: string;
    plan_due: string;
    contract_due: string;
    locked: boolean;
}

const planRows = ref<PlanRow[]>([]);

function openPlan(): void {
    planRows.value = (detail.value?.milestones ?? []).map((m: Milestone) => ({
        id: m.id,
        stage: m.stage,
        name: m.name,
        plan_due: fmtDate(m.plan_due),
        contract_due: fmtDate(m.contract_due),
        locked: m.locked,
    }));
    modal.value = "plan";
}

async function savePlan(): Promise<void> {
    const items = planRows.value
        .filter((row) => !row.locked)
        .map((row) => ({ id: row.id, plan_due: row.plan_due, contract_due: row.contract_due }))
        .filter((row) => row.plan_due || row.contract_due);
    if (!items.length) {
        modalError.value = "还没有填写任何日期";
        return;
    }
    await run(() => saveMilestonePlan(projectId.value, items), "节点计划已保存");
}

// ---------- 里程碑单条 ----------
const msTarget = ref<Milestone | null>(null);
const msForm = ref({ status: "未开始", plan_due: "", contract_due: "", actual_done: "", reviewer: "", review_date: "" });

function openMilestone(m: Milestone): void {
    if (!canManage.value) return;
    msTarget.value = m;
    msForm.value = {
        status: m.status,
        plan_due: fmtDate(m.plan_due),
        contract_due: fmtDate(m.contract_due),
        actual_done: fmtDate(m.actual_done),
        reviewer: m.reviewer || "",
        review_date: fmtDate(m.review_date),
    };
    modal.value = "ms";
}

async function saveMilestone(): Promise<void> {
    if (!msTarget.value) return;
    await run(
        () =>
            updateMilestone(projectId.value, msTarget.value!.id, {
                status: msForm.value.status,
                plan_due: msForm.value.plan_due || undefined,
                contract_due: msForm.value.contract_due || undefined,
                actual_done: msForm.value.actual_done || undefined,
                reviewer: msForm.value.reviewer,
                review_date: msForm.value.review_date || undefined,
            }),
        "里程碑已保存",
    );
}

// ---------- 下发任务 ----------
const taskForm = ref<TaskFormModel>(emptyTaskForm());
const skillOptions = ref<SkillItem[]>([]);
const taskTypes = ref<TaskTypeOption[]>([]);
/** 非部门经理看不到「项目策划」（选了会被后端拒绝）。 */
const visibleTaskTypes = computed(() =>
    isBoss.value ? taskTypes.value : taskTypes.value.filter((t) => t.code !== PROJECT_PLAN_CODE),
);
const contractOptions = ref<ContractApproval[]>([]);
const contractLoading = ref(false);
const activeMembers = computed(() => (detail.value?.members ?? []).filter((m) => m.status === "参与中"));
const stageOptions = computed(() => (detail.value?.milestones ?? []).map((m) => m.stage));
/** 任务类型 → 流程模板阶段（来自项目配置），用于下发任务时自动带出所属阶段。 */
const taskTypeStageMap = computed(() => {
    const map: Record<string, string> = {};
    for (const item of execItems.value) {
        if (item.code && item.stage_key) map[item.code] = item.stage_key;
    }
    return map;
});

function openTask(): void {
    taskForm.value = emptyTaskForm(stageOptions.value[0] || "");
    modal.value = "task";
    if (!skillOptions.value.length) {
        void listSkills()
            .then((items) => (skillOptions.value = items))
            .catch(() => (skillOptions.value = []));
    }
    if (!taskTypes.value.length) {
        void listTaskTypes()
            .then((items) => (taskTypes.value = items))
            .catch(() => (taskTypes.value = []));
    }
    if (isBoss.value && !contractOptions.value.length) {
        contractLoading.value = true;
        void listContractApprovals()
            .then((items) => (contractOptions.value = items))
            .catch(() => (contractOptions.value = []))
            .finally(() => (contractLoading.value = false));
    }
}

async function saveTask(): Promise<void> {
    if (!taskForm.value.task_type_code) {
        modalError.value = "请选择任务类型";
        return;
    }
    if (!taskForm.value.name.trim() || !taskForm.value.owner_id) {
        modalError.value = "任务名称与负责人必填";
        return;
    }
    const codingTask = taskForm.value.task_type_code === "TT18" || taskForm.value.task_type_code === "TT19";
    const effectiveMode = codingTask ? "human" : (taskForm.value.execution_mode === "human" ? "human" : "agent");
    if (effectiveMode === "agent" && !taskForm.value.description.trim()) {
        modalError.value = "智能体执行的任务请填写任务描述";
        return;
    }
    const isProjectPlan = taskForm.value.task_type_code === PROJECT_PLAN_CODE;
    const needsPlanApproval = isProjectPlan && project.value?.source === "钉钉审批";
    if (needsPlanApproval) {
        if (!taskForm.value.contract_instance_id && !project.value?.contract_instance_id) {
            modalError.value = "请选择项目代号（合同签订单）";
            return;
        }
        if (!taskForm.value.source) {
            modalError.value = "请选择项目来源";
            return;
        }
    }
    const hours = taskForm.value.estimate_hours === "" ? 0 : Number(taskForm.value.estimate_hours);
    await run(
        () =>
            createTask(projectId.value, {
                name: taskForm.value.name.trim(),
                description: taskForm.value.description.trim(),
                priority: taskForm.value.priority,
                skills: taskForm.value.skills,
                stage: taskForm.value.stage,
                owner_id: taskForm.value.owner_id,
                plan_start: taskForm.value.plan_start || "",
                plan_due: taskForm.value.plan_due || "",
                estimate_hours: Number.isFinite(hours) ? hours : 0,
                task_type_code: taskForm.value.task_type_code,
                execution_mode: taskForm.value.execution_mode,
                approval: needsPlanApproval
                    ? {
                          contract_instance_id: taskForm.value.contract_instance_id,
                          source: taskForm.value.source,
                      }
                    : undefined,
            }),
        needsPlanApproval ? "任务已下发，钉钉审批已发起" : "任务已下发",
    );
}

/** 任务状态由负责人操作，项目详情只读。 */
/** 打开任务详情（仅项目经理 / 部门经理）。 */
function openTaskDetail(taskId: string): void {
    void router.push(`/tasks/${taskId}`);
}

// ---------- 项目人员 ----------
const personnel = ref<Record<string, string[]>>(emptyPersonnelGroups());
const personnelCandidates = ref<PersonnelCandidate[]>([]);
const personnelQuery = ref("");
const personnelLoading = ref(false);
const primaryManagerId = ref("");
const deleteOpen = ref(false);

function emptyPersonnelGroups(): Record<string, string[]> {
    const out: Record<string, string[]> = {};
    for (const role of PROJECT_ROLES) out[role] = [];
    return out;
}

async function openPersonnel(): Promise<void> {
    modal.value = "personnel";
    modalError.value = "";
    personnelQuery.value = "";
    personnelLoading.value = true;
    try {
        personnelCandidates.value = await listPersonnelCandidates(projectId.value);
        const groups = emptyPersonnelGroups();
        for (const m of detail.value?.members ?? []) {
            if (m.status !== "参与中") continue;
            const role = groups[m.project_role] ? m.project_role : "研发";
            groups[role].push(m.user_id);
        }
        personnel.value = groups;
        const primary = (detail.value?.members ?? []).find(
            (m) => m.status === "参与中" && m.project_role === "项目经理" && m.is_primary,
        );
        primaryManagerId.value = primary?.user_id || groups["项目经理"][0] || "";
    } catch (err) {
        modalError.value = err instanceof Error ? err.message : "读取项目人员失败";
    } finally {
        personnelLoading.value = false;
    }
}

function candidateById(id: string): PersonnelCandidate | undefined {
    return personnelCandidates.value.find((c) => c.id === id);
}

function personName(id: string): string {
    return candidateById(id)?.name || id;
}

function candidateLabel(c: PersonnelCandidate): string {
    const parts = [c.name];
    if (c.dept) parts.push(c.dept);
    if (c.title) parts.push(c.title);
    if (c.status === "已退出") {
        parts.push("已退出");
    } else {
        const current = PROJECT_ROLES.find((role) => personnel.value[role]?.includes(c.id));
        if (current) parts.push("当前：" + current);
    }
    return parts.join(" · ");
}

/** 下拉排除当前岗位已选的人；选其他岗位的人会自动从原岗位移过来。 */
function availableFor(role: string): PersonnelCandidate[] {
    const q = personnelQuery.value.trim();
    return personnelCandidates.value.filter((c) => {
        if (personnel.value[role]?.includes(c.id)) return false;
        if (!q) return true;
        return `${c.name}${c.dept}${c.job_type}${c.title}`.includes(q);
    });
}

/** 搜索结果：直接在结果行里把某人放到某个岗位，或移出项目。 */
const searchResults = computed(() => {
    const q = personnelQuery.value.trim();
    if (!q) return [];
    return personnelCandidates.value
        .filter((c) => `${c.name}${c.dept}${c.job_type}${c.title}`.includes(q))
        .slice(0, 30);
});

function currentRoleOf(id: string): string {
    return PROJECT_ROLES.find((role) => personnel.value[role]?.includes(id)) || "";
}

function assignFromSearch(id: string, event: Event): void {
    const role = (event.target as HTMLSelectElement).value;
    for (const r of PROJECT_ROLES) {
        personnel.value[r] = personnel.value[r].filter((x) => x !== id);
    }
    if (!role) {
        if (primaryManagerId.value === id) {
            primaryManagerId.value = personnel.value["项目经理"][0] || "";
        }
        return;
    }
    personnel.value[role].push(id);
    if (role === "项目经理" && !primaryManagerId.value) primaryManagerId.value = id;
}

function addPersonnel(role: string, event: Event): void {
    const select = event.target as HTMLSelectElement;
    const id = select.value;
    select.value = "";
    if (!id) return;
    for (const r of PROJECT_ROLES) {
        personnel.value[r] = personnel.value[r].filter((x) => x !== id);
    }
    personnel.value[role].push(id);
    if (role === "项目经理" && !primaryManagerId.value) primaryManagerId.value = id;
}

function removePersonnel(role: string, id: string): void {
    personnel.value[role] = personnel.value[role].filter((x) => x !== id);
    if (primaryManagerId.value === id) {
        primaryManagerId.value = personnel.value["项目经理"][0] || "";
    }
}

function setPrimaryManager(id: string): void {
    primaryManagerId.value = id;
}

async function savePersonnel(): Promise<void> {
    const managers = personnel.value["项目经理"];
    if (!managers.length) {
        modalError.value = "至少选择一位项目经理";
        return;
    }
    if (!primaryManagerId.value || !managers.includes(primaryManagerId.value)) {
        modalError.value = "请指定主项目经理";
        return;
    }
    const members = PROJECT_ROLES.flatMap((role) =>
        personnel.value[role].map((userID) => ({ user_id: userID, project_role: role })),
    );
    if (!members.length) {
        modalError.value = "请至少选择一位项目人员";
        return;
    }
    saving.value = true;
    modalError.value = "";
    try {
        await saveProjectPersonnel(projectId.value, members, primaryManagerId.value);
        toast.success("项目人员已保存");
        closeModal();
        await load();
    } catch (err) {
        modalError.value = err instanceof Error ? err.message : "保存失败";
    } finally {
        saving.value = false;
    }
}

async function confirmDeleteProject(): Promise<void> {
    deleteOpen.value = false;
    try {
        await deleteProject(projectId.value);
        await router.push("/");
    } catch (err) {
        toast.error(err instanceof Error ? err.message : "删除项目失败");
    }
}

// ---------- 汇总 ----------
/** 任务所属阶段在当前阶段之后，说明是跨阶段下发的任务。 */
function isCrossStageTask(t: Task): boolean {
    const stages = (detail.value?.milestones ?? []).map((m) => m.stage);
    const taskIdx = stages.indexOf(t.stage);
    const currentIdx = stages.indexOf(project.value?.current_stage || "");
    return taskIdx >= 0 && currentIdx >= 0 && taskIdx > currentIdx;
}

const taskSummary = computed(() => {
    const tasks = detail.value?.tasks ?? [];
    return {
        total: tasks.length,
        open: tasks.filter((t) => t.status === "未开始" || t.status === "进行中" || t.status === "已延期").length,
        done: tasks.filter((t) => t.status === "已完成").length,
        overdue: tasks.filter((t) => t.overdue).length,
    };
});

const memberSummary = computed(() => {
    const members = detail.value?.members ?? [];
    return { active: members.filter((m) => m.status === "参与中").length, total: members.length };
});

const riskForm = ref<RiskFormModel>(emptyRiskForm());
const riskTarget = ref<Risk | null>(null);

function openRiskCreate(): void {
    riskForm.value = emptyRiskForm();
    riskTarget.value = null;
    modal.value = "riskitem";
}

function openRiskEdit(r: Risk): void {
    if (!canManage.value) return;
    riskForm.value = {
        ...emptyRiskForm(),
        id: r.id,
        title: r.title,
        type: r.type,
        level: r.level,
        impact: r.impact,
        action: r.action,
        owner_id: r.owner_id || "",
        target_date: fmtDate(r.target_date),
        status: r.status,
        resolved_date: fmtDate(r.resolved_date),
    };
    riskTarget.value = r;
    modal.value = "riskitem";
}

async function saveRisk(): Promise<void> {
    const f = riskForm.value;
    if (!f.title.trim()) {
        modalError.value = "标题必填";
        return;
    }
    if (f.status === "已解决" && !f.resolved_date) {
        modalError.value = "请填写解决日期";
        return;
    }
    const base = {
        title: f.title.trim(),
        type: f.type,
        level: f.level,
        impact: f.impact.trim(),
        action: f.action.trim(),
        owner_id: f.owner_id,
        target_date: f.target_date || undefined,
    };
    if (f.id) {
        await run(
            () =>
                updateRisk(f.id, {
                    ...base,
                    status: f.status,
                    resolved_date: f.status === "已解决" ? f.resolved_date : undefined,
                }),
            "风险已更新",
        );
        return;
    }
    await run(() => createRisk(projectId.value, base), "风险已登记");
}

/** 目标解决日已过且未解决。 */
function riskOverdue(r: Risk): boolean {
    if (r.status === "已解决" || !r.target_date) return false;
    const today = new Date();
    today.setHours(0, 0, 0, 0);
    return new Date(r.target_date) < today;
}

// ---------- 项目变更 ----------
const changes = ref<ChangeRecord[]>([]);
const changeOpen = ref(false);
const changeDetailOpen = ref(false);
const changeDetailItem = ref<ChangeRecord | null>(null);

function openChangeDetail(c: ChangeRecord): void {
    changeDetailItem.value = c;
    changeDetailOpen.value = true;
}

function riskLevelTone(level: string): string {
    if (level === "高") return "border-danger/40 bg-danger-soft text-danger";
    if (level === "中") return "border-amber-500/40 bg-amber-50 text-amber-700";
    return "border-line bg-paper text-ink-soft";
}

const riskSummary = computed(() => {
    const risks = detail.value?.risks ?? [];
    const open = risks.filter((r) => r.status !== "已解决");
    return { open: open.length, total: risks.length, high: open.filter((r) => r.level === "高").length };
});

const budgetAlert = computed(() => {
    const p = project.value;
    if (!p || p.budget === null || p.cost_actual === null) return "未填，不判定";
    return p.cost_actual > p.budget ? `超支 ${(p.cost_actual - p.budget).toFixed(1)} 万` : "未超支";
});

/** 策划书状态配色。 */
function planTone(status: string): string {
    if (status === "已上传") return "border-emerald-600/30 bg-emerald-50 text-emerald-700";
    if (status === "待完成项目策划任务") return "border-amber-500/40 bg-amber-50 text-amber-700";
    return "border-line bg-paper text-ink-faint";
}

/** 打开项目策划书预览。 */
function openPlanPreview(): void {
    if (!detail.value?.plan.uploaded) return;
    planPreviewEndpoint.value = projectPlanPreviewURL(projectId.value);
    planPreviewOpen.value = true;
}

/** 文件大小显示。 */
function sizeText(size: number): string {
    if (!size) return "";
    if (size < 1024) return `${size} B`;
    if (size < 1024 * 1024) return `${Math.round(size / 1024)} KB`;
    return `${(size / 1024 / 1024).toFixed(1)} MB`;
}

/** 某阶段的门禁结果。 */
function gateFor(stage: string): GateInfo | undefined {
    return detail.value?.gates.find((g) => g.stage_key === stage);
}

/** 门禁状态配色。 */
function taskStatusTone(status: string): string {
    if (status === "已完成") return "border-emerald-600/30 bg-emerald-50 text-emerald-700";
    if (status === "进行中") return "border-accent/30 bg-accent/5 text-accent";
    if (status === "已延期") return "border-danger/40 bg-danger-soft text-danger";
    if (status === "已废弃") return "border-line bg-paper text-ink-faint";
    return "border-line bg-paper text-ink-soft";
}

function execOrderIndex(stage: string, taskTypeCode: string): number {
    const code = (taskTypeCode || "").trim();
    if (!code) return Number.MAX_SAFE_INTEGER;
    const idx = execItems.value.findIndex((it) => it.stage_key === stage && it.code === code);
    return idx >= 0 ? idx : Number.MAX_SAFE_INTEGER;
}

function sortTasksByExecOrder(list: Task[]): Task[] {
    return list
        .map((t, i) => ({ t, i }))
        .sort((a, b) => {
            const oa = execOrderIndex(a.t.stage, a.t.task_type_code || "");
            const ob = execOrderIndex(b.t.stage, b.t.task_type_code || "");
            if (oa !== ob) return oa - ob;
            return a.i - b.i;
        })
        .map((x) => x.t);
}

function milestoneDoneCount(stage: string): number {
    return tasksForStage(stage).filter((t) => t.status === "已完成").length;
}

function tasksForStage(stage: string): Task[] {
    const list = (detail.value?.tasks ?? []).filter((t) => t.stage === stage);
    return sortTasksByExecOrder(list);
}

/** 该阶段已规划但还没下发的任务：执行配置里有、任务尚未生成，按配置顺序排列。 */
function plannedTasksForStage(stage: string): ProjectExecutionItem[] {
    const issued = new Set(tasksForStage(stage).map((t) => t.task_type_code));
    return execItems.value.filter((i) => i.stage_key === stage && !i.skip && !issued.has(i.code));
}

/** 有未跳过任务模板的阶段集合——与执行配置同源（执行配置默认视图看到哪些阶段，里程碑就显示哪些）。 */
const stageHasVisibleTasks = computed(() => {
    const stages = new Set<string>();
    for (const item of execItems.value) {
        if (item.stage_key && !item.skip) stages.add(item.stage_key);
    }
    return stages;
});

/** 里程碑与任务：只展示有未跳过任务的阶段——没配任务或全部跳过的阶段不显示；有任务但还没下发的照常显示。 */
const visibleMilestones = computed(() => {
    const milestones = detail.value?.milestones ?? [];
    // 执行配置没加载到时退回「已下发任务」口径，避免整段空白。
    if (!execItems.value.length) {
        return milestones.filter((m) => tasksForStage(m.stage).length > 0);
    }
    return milestones.filter((m) => stageHasVisibleTasks.value.has(m.stage));
});

const orphanTasks = computed(() => {
    const stages = new Set((detail.value?.milestones ?? []).map((m) => m.stage));
    const list = (detail.value?.tasks ?? []).filter((t) => !t.stage || !stages.has(t.stage));
    return sortTasksByExecOrder(list);
});

function gateTone(status?: string): string {
    if (status === "通过") return "border-emerald-600/30 bg-emerald-50 text-emerald-700";
    if (status === "驳回") return "border-danger/40 bg-danger-soft text-danger";
    return "border-line bg-paper text-ink-faint";
}

/** 门禁未通过的原因摘要。 */
function gateSummary(g?: GateInfo): string {
    if (!g) return "阶段门禁尚未评估";
    const result = g.result as {
        missing_tasks?: unknown;
        waiting_tasks?: unknown;
        pending_tasks?: unknown;
        missing_deliverables?: unknown;
        pending_reviews?: unknown;
    };
    const count = (value: unknown) => (Array.isArray(value) ? value.length : 0);
    const parts: string[] = [];
    if (count(result.missing_tasks)) parts.push(`缺少任务 ${count(result.missing_tasks)} 项`);
    if (count(result.waiting_tasks)) parts.push(`等待前置 ${count(result.waiting_tasks)} 项`);
    if (count(result.pending_tasks)) parts.push(`未完成任务 ${count(result.pending_tasks)} 项`);
    if (count(result.missing_deliverables)) parts.push(`缺少交付物 ${count(result.missing_deliverables)} 项`);
    if (count(result.pending_reviews)) parts.push(`待复核 ${count(result.pending_reviews)} 项`);
    if (parts.length) return parts.join("；");
    return g.status === "通过" ? "门禁通过" : "门禁未通过";
}

/** 项目启动后静默刷新详情，及时同步后台下发/推进后的任务状态。 */
let refreshTimer: number | undefined;
let refreshing = false;

async function refreshSilently(): Promise<void> {
    if (loading.value || refreshing || modal.value || document.hidden) return;
    refreshing = true;
    try {
        const [projectDetail, execCfg] = await Promise.all([
            getProject(projectId.value),
            getExecutionConfig(projectId.value).catch(() => null),
        ]);
        detail.value = projectDetail;
        if (execCfg) {
            execItems.value = execCfg.items;
            execMembers.value = execCfg.members;
            skipLocked.value = execCfg.skip_locked;
            projectStarted.value = execCfg.started;
        }
    } catch {
        // 轮询失败静默处理，下一次继续刷新
    } finally {
        refreshing = false;
    }
}

onMounted(async () => {
    await load();
    refreshTimer = window.setInterval(() => {
        void refreshSilently();
    }, 4000);
});

onUnmounted(() => {
    if (refreshTimer) window.clearInterval(refreshTimer);
});
</script>

<template>
    <section class="mx-auto max-w-[1180px]">
        <button class="btn-ghost -ml-2 text-[12px]" type="button" @click="router.back()">← 返回</button>

        <p v-if="error" class="rounded-md mt-4 border border-danger/30 bg-danger-soft/60 px-4 py-3 text-[12.5px] text-danger">
            {{ error }}
        </p>
        <div v-else-if="loading" class="rounded-lg mt-4 border border-line bg-white px-5 py-16 text-center text-[12.5px] text-ink-faint">
            正在加载…
        </div>

        <template v-else-if="detail && project">
            <!-- 头部 -->
            <header class="mt-3 border border-line bg-white px-6 py-5">
                <div class="flex flex-wrap items-start justify-between gap-4">
                    <div class="min-w-0">
                        <div class="flex flex-wrap items-center gap-2">
                            <h2 class="font-display text-[24px] leading-tight tracking-tight text-ink">{{ project.name }}</h2>
                            <span class="rounded border border-line bg-paper px-2 py-0.5 text-[10.5px] text-ink-soft">
                                {{ project.type }}
                            </span>
                            <span class="rounded border border-line bg-white px-2 py-0.5 text-[10.5px] text-ink-faint">
                                {{ project.source || "平台自建" }}
                            </span>
                            <span v-if="project.risk_flag" class="rounded border px-2 py-0.5 text-[10.5px]" :class="riskTone(project.risk_flag)">
                                {{ project.risk_flag }}
                            </span>
                            <span class="rounded border px-2 py-0.5 text-[10.5px]" :class="statusTone(project.status)">
                                {{ project.status }}
                            </span>
                            <span
                                v-if="project.contract_status"
                                class="rounded border border-danger/40 bg-danger-soft px-2 py-0.5 text-[10.5px] text-danger"
                            >
                                合同{{ project.contract_status }}
                            </span>
                        </div>
                        <p class="mt-2 text-[12px] text-ink-faint">
                            <span>编号 {{ project.code || "暂无" }}</span>
                            <span v-if="project.customer"> · 客户 {{ project.customer }}</span>
                            <span v-if="project.managers"> · 项目经理 {{ project.managers }}</span>
                            <span v-if="project.plan_start || project.plan_end">
                                · {{ fmtDate(project.plan_start) }} ~ {{ fmtDate(project.plan_end) }}
                            </span>
                        </p>
                        
                    </div>
                    <div class="text-right">
                        <p class="font-display text-[26px] leading-none text-ink">
                            {{ project.progress === null ? "—" : project.progress + "%" }}
                        </p>
                        <p class="mt-1 text-[10.5px] text-ink-faint">任务完成</p>
                    </div>
                </div>

                <div v-if="canManage || isBoss" class="mt-4 flex flex-wrap gap-2 border-t border-line pt-4">
                    <button v-if="canManage && hasCap('task-board', 'CREATE')" class="btn-solid !py-1.5 text-[12px]" type="button" @click="openTask">+ 下发任务</button>
                    <button v-if="isBoss" class="btn-quiet !py-1.5 text-[12px]" type="button" @click="openInfo">编辑信息</button>
                    <button v-if="isBoss" class="btn-quiet !py-1.5 text-[12px]" type="button" @click="openStatus">
                        状态：{{ project.status }}
                    </button>
                    <button
                        v-if="canManage && project?.status === '未开始' && !hasPendingStart"
                        class="btn-solid !py-1.5 text-[12px]"
                        type="button"
                        :disabled="startingProject"
                        @click="resubmitProjectStart"
                    >
                        {{ startingProject ? "提交中…" : "重新启动" }}
                    </button>
                    <button v-if="canManage" class="btn-quiet !py-1.5 text-[12px]" type="button" @click="openPlan">填写节点计划</button>
                    <button v-if="canManage" class="btn-quiet !py-1.5 text-[12px]" type="button" @click="openExecConfig">项目配置</button>
                    <button v-if="isBoss" class="btn-quiet !py-1.5 text-[12px]" type="button" @click="openPersonnel">项目人员</button>
                    <button v-if="isBoss" class="btn-quiet !py-1.5 text-[12px]" type="button" @click="openRisk">标记风险</button>
                    <button v-if="isBoss" class="btn-quiet !py-1.5 text-[12px] !text-danger" type="button" @click="deleteOpen = true">
                        删除项目
                    </button>
                </div>
            </header>

            <!-- 阶段推进待确认（L2 项目经理 / L3 部门经理） -->
            <section v-if="detail.pending_decisions.length" class="rounded-md mt-4 shell-card border-amber-500/30">
                <header class="flex flex-wrap items-center justify-between gap-2 border-b border-line px-5 py-3">
                    <h3 class="font-display text-[15px] text-ink">阶段推进待确认</h3>
                    <span class="text-[10.5px] text-ink-faint">{{ detail.pending_decisions.length }} 项</span>
                </header>
                <ul class="divide-y divide-line">
                    <li v-for="d in detail.pending_decisions" :key="d.id" class="px-5 py-4">
                        <div class="flex flex-wrap items-center gap-2">
                            <span class="text-[13px] text-ink">{{ d.title }}</span>
                            <span class="rounded border px-1.5 py-0.5 text-[10.5px]" :class="decisionRiskTone(d.risk_level)">
                                {{ d.risk_level }}
                            </span>
                            <span class="ml-auto text-[10.5px] text-ink-faint">{{ d.agent_name }}</span>
                        </div>
                        <p class="mt-1 text-[11.5px] leading-relaxed text-ink-soft">{{ d.reason }}</p>
                        <ul v-if="decisionDrafts(d).length" class="mt-2 flex flex-wrap gap-1.5">
                            <li
                                v-for="task in decisionDrafts(d)"
                                :key="task.name"
                                class="border border-line bg-paper px-1.5 py-0.5 text-[10.5px] text-ink-soft"
                            >
                                {{ task.name }}<template v-if="task.estimate_hours"> · {{ task.estimate_hours }}h</template>
                            </li>
                        </ul>
                        <div
                            v-if="d.action === 'procurement.approval_start'"
                            class="mt-2 flex flex-wrap items-center gap-2 text-[11px] text-ink-soft"
                        >
                            <span class="border border-line bg-paper px-1.5 py-0.5">
                                采购清单 {{ procurementSummary(d).items ?? 0 }} 项
                            </span>
                            <span class="border border-line bg-paper px-1.5 py-0.5">
                                金额 {{ procurementSummary(d).amount || "0" }} 元
                            </span>
                            <a
                                v-if="procurementSummary(d).link"
                                :href="procurementSummary(d).link"
                                target="_blank"
                                rel="noreferrer"
                                class="text-accent hover:underline"
                            >查看清单</a>
                        </div>
                        <div class="mt-3 flex flex-wrap items-center gap-2">
                            <template v-if="canDecideDecision(d)">
                                <button
                                    class="btn-solid !py-1.5 text-[12px]"
                                    type="button"
                                    :disabled="deciding === d.id"
                                    @click="openDecisionConfirm(d)"
                                >
                                    确认
                                </button>
                            </template>
                            <span v-else class="text-[11px] text-ink-faint">
                                {{ d.risk_level === "L3" ? "等待部门经理确认" : "等待项目经理确认" }}
                            </span>
                        </div>
                    </li>
                </ul>
            </section>

            <!-- ① 里程碑与任务 -->
            <section class="mt-4 shell-card">
                <header class="flex items-center justify-between border-b border-line px-4 py-2.5">
                    <h3 class="font-display text-[15px] text-ink">① 里程碑与任务</h3>
                    <span v-if="projectStarted" class="text-[11px] text-ink-faint">
                        {{ visibleMilestones.length }} 个里程碑 · {{ taskSummary.total }} 个任务
                    </span>
                </header>

                <div v-if="!projectStarted" class="px-4 py-5 text-[12px] text-ink-faint">项目启动之后生成</div>

                <div v-else-if="!visibleMilestones.length && !detail.tasks.length" class="px-4 py-5 text-[12px] text-ink-faint">暂无里程碑与任务</div>

                <div v-else class="divide-y divide-line">
                    <div v-for="m in visibleMilestones" :key="m.id" class="px-4 py-2.5">
                        <div
                            class="flex flex-wrap items-center gap-x-2 gap-y-1 text-[12px]"
                            :class="canManage ? 'cursor-pointer' : ''"
                            @click="openMilestone(m)"
                        >
                            <span class="font-display text-[13px] font-bold text-ink">{{ m.stage }}</span>
                            <span class="rounded border px-1.5 py-0.5 text-[10px] leading-none" :class="taskStatusTone(m.status)">{{ m.status }}</span>
                            <span
                                v-if="m.blocking === false"
                                class="rounded border border-accent/40 bg-accent/5 px-1.5 py-0.5 text-[10px] leading-none text-accent"
                                title="并行支线：不阻塞后续阶段，按自己的启动时机进行"
                            >并行</span>
                            <span
                                v-if="m.blocking !== false"
                                class="rounded border px-1.5 py-0.5 text-[10px] leading-none"
                                :class="gateTone(gateFor(m.stage)?.status)"
                                :title="gateSummary(gateFor(m.stage))"
                            >门禁 {{ gateFor(m.stage)?.status || "—" }}</span>
                            <span class="text-[10.5px] text-ink-faint">{{ milestoneDoneCount(m.stage) }}/{{ tasksForStage(m.stage).length + plannedTasksForStage(m.stage).length }} 完成</span>
                            <span class="ml-auto text-[10.5px] text-ink-faint">
                                计划 {{ fmtDate(m.plan_due) || "—" }}
                                <span class="mx-1 text-line">/</span>
                                合同 {{ fmtDate(m.contract_due) || "—" }}
                                <span class="mx-1 text-line">/</span>
                                实际 {{ fmtDate(m.actual_done) || "—" }}
                            </span>
                        </div>

                        <div v-if="m.status !== '未开始' || tasksForStage(m.stage).length || plannedTasksForStage(m.stage).length" class="mt-2 overflow-x-auto">
                            <table class="w-full table-fixed text-[12px]">
                                <colgroup>
                                    <col style="width: 38%" />
                                    <col style="width: 12%" />
                                    <col style="width: 26%" />
                                    <col style="width: 14%" />
                                    <col style="width: 10%" />
                                </colgroup>
                                <thead class="bg-paper text-left text-[10.5px] tracking-[0.04em] text-ink-faint">
                                    <tr>
                                        <th class="px-3 py-1.5 font-medium">任务</th>
                                        <th class="px-3 py-1.5 font-medium">负责人</th>
                                        <th class="px-3 py-1.5 font-medium">计划</th>
                                        <th class="px-3 py-1.5 font-medium">预估 / 实际</th>
                                        <th class="px-3 py-1.5 font-medium">状态</th>
                                    </tr>
                                </thead>
                                <tbody class="divide-y divide-line">
                                    <tr
                                        v-for="t in tasksForStage(m.stage)"
                                        :key="t.id"
                                        :class="[{ 'bg-danger-soft/40': t.overdue }, canManage ? 'cursor-pointer hover:bg-paper' : '']"
                                        @click="canManage && openTaskDetail(t.id)"
                                    >
                                        <td class="truncate px-3 py-1.5 text-ink" :title="t.name">
                                            {{ t.name }}
                                            <span
                                                v-if="isCrossStageTask(t)"
                                                class="ml-1 rounded border border-amber-500/40 bg-amber-50 px-1 py-0.5 text-[9.5px] text-amber-700"
                                                title="前置任务已完成，任务属于后续阶段"
                                            >跨阶段</span>
                                        </td>
                                        <td class="truncate px-3 py-1.5 text-ink-soft">{{ t.owner_name }}</td>
                                        <td class="truncate px-3 py-1.5 text-ink-soft">{{ fmtDate(t.plan_start) || "—" }} ~ {{ fmtDate(t.plan_due) || "—" }}</td>
                                        <td class="px-3 py-1.5 text-ink-soft">{{ t.estimate_hours }} / {{ t.actual_hours }} h</td>
                                        <td class="px-3 py-1.5">
                                            <span class="inline-block rounded border px-1.5 py-0.5 text-[10px] leading-none" :class="taskStatusTone(t.status)" :title="t.void_reason || ''">{{ t.status }}</span>
                                        </td>
                                    </tr>
                                    <tr
                                        v-for="p in plannedTasksForStage(m.stage)"
                                        :key="p.code"
                                        :title="`${p.name}：按项目配置规划，阶段推进后自动生成`"
                                    >
                                        <td class="truncate px-3 py-1.5 text-ink-faint">{{ p.name }}</td>
                                        <td class="truncate px-3 py-1.5 text-ink-faint">{{ p.auto_owner_name || p.default_project_role || "—" }}</td>
                                        <td class="px-3 py-1.5 text-ink-faint">—</td>
                                        <td class="px-3 py-1.5 text-ink-faint">—</td>
                                        <td class="px-3 py-1.5">
                                            <span class="inline-block rounded border border-line bg-paper px-1.5 py-0.5 text-[10px] leading-none text-ink-faint">未下发</span>
                                        </td>
                                    </tr>
                                </tbody>
                            </table>
                        </div>
                    </div>

                    <div v-if="orphanTasks.length" class="px-4 py-2.5">
                        <div class="flex items-center gap-2 text-[12px]">
                            <span class="font-display text-[13px] text-ink">未归入里程碑</span>
                            <span class="text-[10.5px] text-ink-faint">{{ orphanTasks.length }} 个任务</span>
                        </div>
                        <div class="mt-2 overflow-x-auto">
                            <table class="w-full table-fixed text-[12px]">
                                <colgroup>
                                    <col style="width: 38%" />
                                    <col style="width: 12%" />
                                    <col style="width: 26%" />
                                    <col style="width: 14%" />
                                    <col style="width: 10%" />
                                </colgroup>
                                <thead class="bg-paper text-left text-[10.5px] tracking-[0.04em] text-ink-faint">
                                    <tr>
                                        <th class="px-3 py-1.5 font-medium">任务</th>
                                        <th class="px-3 py-1.5 font-medium">负责人</th>
                                        <th class="px-3 py-1.5 font-medium">计划</th>
                                        <th class="px-3 py-1.5 font-medium">预估 / 实际</th>
                                        <th class="px-3 py-1.5 font-medium">状态</th>
                                    </tr>
                                </thead>
                                <tbody class="divide-y divide-line">
                                    <tr
                                        v-for="t in orphanTasks"
                                        :key="t.id"
                                        :class="[{ 'bg-danger-soft/40': t.overdue }, canManage ? 'cursor-pointer hover:bg-paper' : '']"
                                        @click="canManage && openTaskDetail(t.id)"
                                    >
                                        <td class="truncate px-3 py-1.5 text-ink" :title="t.name">{{ t.name }}</td>
                                        <td class="truncate px-3 py-1.5 text-ink-soft">{{ t.owner_name }}</td>
                                        <td class="truncate px-3 py-1.5 text-ink-soft">{{ fmtDate(t.plan_start) || "—" }} ~ {{ fmtDate(t.plan_due) || "—" }}</td>
                                        <td class="px-3 py-1.5 text-ink-soft">{{ t.estimate_hours }} / {{ t.actual_hours }} h</td>
                                        <td class="px-3 py-1.5">
                                            <span class="inline-block rounded border px-1.5 py-0.5 text-[10px] leading-none" :class="taskStatusTone(t.status)" :title="t.void_reason || ''">{{ t.status }}</span>
                                        </td>
                                    </tr>
                                </tbody>
                            </table>
                        </div>
                    </div>
                </div>
            </section>

            <!-- ② 合同与预算 -->
            <section class="mt-4 grid gap-4 lg:grid-cols-2">
                <div class="shell-card">
                    <header class="border-b border-line px-5 py-3">
                        <h3 class="font-display text-[15px] text-ink">② 合同与预算</h3>
                    </header>
                    <dl class="divide-y divide-line text-[12.5px]">
                        <div class="flex justify-between px-5 py-2.5">
                            <dt class="text-ink-faint">合同金额</dt>
                            <dd class="text-ink">{{ fmtWan(project.contract_amount) }}</dd>
                        </div>
                        <div class="flex justify-between px-5 py-2.5">
                            <dt class="text-ink-faint">预算</dt>
                            <dd class="text-ink">{{ fmtWan(project.budget) }}</dd>
                        </div>
                        <div class="flex justify-between px-5 py-2.5">
                            <dt class="text-ink-faint">已发生成本</dt>
                            <dd :class="budgetAlert.startsWith('超支') ? 'text-danger' : 'text-ink'">
                                {{ fmtWan(project.cost_actual) }}
                                <span class="ml-2 text-[11px] text-ink-faint">{{ budgetAlert }}</span>
                            </dd>
                        </div>
                        <div class="flex justify-between px-5 py-2.5">
                            <dt class="text-ink-faint">人力预算 / 费率</dt>
                            <dd class="text-ink">
                                {{ fmtWan(project.labor_budget) }} /
                                {{ project.labor_rate === null ? "未设置" : project.labor_rate + " 元·时" }}
                            </dd>
                        </div>
                    </dl>
                </div>

                <div class="shell-card">
                    <header class="flex flex-wrap items-center justify-between gap-2 border-b border-line px-5 py-3">
                        <h3 class="font-display text-[15px] text-ink">附件</h3>
                        <span class="rounded border px-2 py-0.5 text-[10.5px]" :class="planTone(detail.plan.status)">
                            {{ detail.plan.status }}
                        </span>
                    </header>
                    <div class="divide-y divide-line text-[12.5px]">
                        <div class="flex items-center gap-3 px-5 py-3">
                            <span class="w-24 shrink-0 text-ink-faint">策划书</span>
                            <template v-if="detail.plan.uploaded">
                                <a
                                    :href="projectPlanURL(projectId)"
                                    target="_blank"
                                    rel="noopener"
                                    class="min-w-0 flex-1 truncate text-ink hover:text-accent"
                                >
                                    {{ detail.plan.file_name }}
                                </a>
                                <span class="shrink-0 text-[10.5px] text-ink-faint">{{ sizeText(detail.plan.size) }}</span>
                                <button class="btn-ghost !py-0.5 text-[11px]" type="button" @click="openPlanPreview">预览</button>
                            </template>
                            <span v-else class="min-w-0 flex-1 truncate text-ink-faint">未上传</span>
                        </div>
                        <div class="flex flex-wrap items-center gap-3 px-5 py-3">
                            <span class="w-24 shrink-0 text-ink-faint">文件目录</span>
                            <template v-if="fileDir && fileDir.status !== 'none' && fileDir.dir_name">
                                <a
                                    v-if="fileDir.link"
                                    :href="fileDir.link"
                                    target="_blank"
                                    rel="noopener"
                                    class="min-w-0 flex-1 truncate text-ink hover:text-accent"
                                >
                                    {{ fileDir.dir_name }}
                                </a>
                                <span v-else class="min-w-0 flex-1 truncate text-ink">{{ fileDir.dir_name }}</span>
                                <span
                                    class="shrink-0 rounded border px-1.5 py-0.5 text-[10.5px]"
                                    :class="fileDirTone(fileDir.status)"
                                >
                                    {{ fileDirText(fileDir.status) }}
                                </span>
                            </template>
                            <span v-else class="min-w-0 flex-1 truncate text-ink-faint">未创建</span>
                            <button
                                v-if="canRebuildDir"
                                class="btn-ghost !py-0.5 text-[11px]"
                                type="button"
                                :disabled="rebuildingDir"
                                @click="rebuildDir"
                            >
                                {{ rebuildingDir ? "补建中…" : "补建目录" }}
                            </button>
                        </div>
                    </div>
                    <p class="px-5 py-2 text-[10.5px] leading-relaxed text-ink-faint">
                        <template v-if="detail.plan.uploaded && detail.plan.uploader_name">
                            {{ detail.plan.uploader_name }} 于 {{ fmtDate(detail.plan.uploaded_at) }} 上传 ·
                        </template>
                        由「项目策划」任务的产出（.docx）解析，完成任务后填入阶段计划与预算。
                    </p>
                </div>
            </section>
<!-- ③ 项目成员 -->
            <section class="mt-4 shell-card">
                <header class="flex flex-wrap items-center justify-between gap-2 border-b border-line px-5 py-3">
                    <h3 class="font-display text-[15px] text-ink">③ 项目成员</h3>
                    <p class="text-[11px] text-ink-faint">参与中 {{ memberSummary.active }} 人 · 记录共 {{ memberSummary.total }} 条</p>
                </header>
                <div v-if="!detail.members.length" class="px-5 py-6 text-[12px] text-ink-faint">还没有成员</div>
                <ul v-else class="divide-y divide-line">
                    <li
                        v-for="m in detail.members"
                        :key="m.user_id"
                        class="flex flex-wrap items-center gap-3 px-5 py-2.5 text-[12.5px]"
                        :class="m.status === '已退出' ? 'text-ink-faint' : 'text-ink'"
                    >
                        <span class="w-20 shrink-0">{{ m.name }}</span>
                        <span class="w-24 shrink-0 text-[11.5px] text-ink-soft">
                            {{ m.project_role }}
                            <span v-if="m.project_role === '项目经理' && m.is_primary" class="ml-1 text-[10px] text-accent">主</span>
                        </span>
                        <span class="w-16 shrink-0 text-[11.5px] text-ink-faint">{{ m.job_type }}</span>
                        <span class="text-[11.5px] text-ink-faint">{{ m.status }}</span>
                        <span class="ml-auto text-[11px] text-ink-faint">投入 {{ m.allocation }}%</span>
                    </li>
                </ul>
            </section>

            <!-- ④ 风险管理 -->
            <section id="risk-section" class="mt-4 shell-card">
                <header class="flex flex-wrap items-center justify-between gap-2 border-b border-line px-5 py-3">
                    <div class="flex items-center gap-3">
                        <h3 class="font-display text-[15px] text-ink">④ 风险管理</h3>
                        <p class="text-[11px] text-ink-faint">
                            未解决 {{ riskSummary.open }} 项 · 共 {{ riskSummary.total }} 项
                            <template v-if="riskSummary.high"> · <span class="text-danger">高等级 {{ riskSummary.high }} 项</span></template>
                        </p>
                    </div>
                    <button v-if="canManage && hasCap('risk-board', 'CREATE')" class="btn-quiet !py-1 text-[11.5px]" type="button" @click="openRiskCreate">
                        + 登记风险
                    </button>
                </header>
                <div v-if="!detail.risks.length" class="px-5 py-6 text-[12px] text-ink-faint">暂无风险</div>
                <ul v-else class="divide-y divide-line">
                    <li
                        v-for="r in detail.risks"
                        :key="r.id"
                        class="px-5 py-3 text-[12.5px]"
                        :class="canManage ? 'cursor-pointer hover:bg-paper' : ''"
                        @click="openRiskEdit(r)"
                    >
                        <div class="flex flex-wrap items-center gap-2">
                            <span class="font-mono text-[10.5px] text-ink-faint">{{ r.code }}</span>
                            <span class="text-ink">{{ r.title }}</span>
                            <span class="rounded border px-1.5 py-0.5 text-[10.5px]" :class="riskLevelTone(r.level)">{{ r.level }}</span>
                            <span class="rounded border border-line bg-white px-1.5 py-0.5 text-[10.5px] text-ink-soft">{{ r.type }}</span>
                            <span class="text-[11px]" :class="r.status === '已解决' ? 'text-ink-faint' : 'text-ink-soft'">{{ r.status }}</span>
                            <span v-if="riskOverdue(r)" class="text-[10.5px] text-danger">已超期</span>
                            <span v-if="r.owner_name" class="ml-auto text-[11px] text-ink-faint">
                                责任人 {{ r.owner_name }}
                                <template v-if="r.target_date"> · 目标 {{ fmtDate(r.target_date) }}</template>
                                <template v-if="r.resolved_date"> · 解决 {{ fmtDate(r.resolved_date) }}</template>
                            </span>
                        </div>
                        <p v-if="r.description" class="mt-1 text-[11.5px] leading-relaxed text-ink-soft">{{ r.description }}</p>
                        <p v-if="r.action" class="mt-1 text-[11.5px] leading-relaxed text-ink-faint">应对：{{ r.action }}</p>
                    </li>
                </ul>
            </section>

            <!-- ⑤ 项目变更 -->
            <section class="mt-4 shell-card">
                <header class="flex flex-wrap items-center justify-between gap-2 border-b border-line px-5 py-3">
                    <div class="flex items-center gap-3">
                        <h3 class="font-display text-[15px] text-ink">⑤ 项目变更</h3>
                        <p class="text-[11px] text-ink-faint">共 {{ changes.length }} 条</p>
                    </div>
                    <button v-if="canManage && hasCap('change-board', 'CREATE')" class="btn-quiet !py-1 text-[11.5px]" type="button" @click="changeOpen = true">
                        + 发起变更
                    </button>
                </header>
                <div v-if="!changes.length" class="px-5 py-6 text-[12px] text-ink-faint">暂无变更</div>
                <ul v-else class="divide-y divide-line">
                    <li
                        v-for="c in changes"
                        :key="c.id"
                        class="cursor-pointer px-5 py-3 text-[12.5px] hover:bg-paper"
                        @click="openChangeDetail(c)"
                    >
                        <div class="flex flex-wrap items-center gap-2">
                            <span class="font-mono text-[10.5px] text-ink-faint">{{ c.code }}</span>
                            <span class="rounded border border-line bg-paper px-1.5 py-0.5 text-[10.5px] text-ink-soft">{{ c.type }}</span>
                            <span class="text-ink">{{ c.content }}</span>
                            <span
                                class="rounded border px-1.5 py-0.5 text-[10.5px]"
                                :class=" 
                                    c.approval_status === '已通过'
                                        ? 'border-emerald-600/30 bg-emerald-50 text-emerald-700'
                                        : c.approval_status === '已否决'
                                          ? 'border-danger/40 bg-danger-soft text-danger'
                                          : c.approval_status === '已撤销'
                                            ? 'border-line bg-paper text-ink-faint'
                                            : 'border-amber-500/40 bg-amber-50 text-amber-700'
                                "
                            >
                                {{ c.approval_status }}
                            </span>
                            <span class="ml-auto text-[11px] text-ink-faint">{{ c.applicant_name }} · {{ fmtDate(c.applied_on) }}</span>
                        </div>
                    </li>
                </ul>
            </section>

        </template>

        <!-- ========== 弹窗 ========== -->
        <Modal :open="modal === 'info'" title="编辑项目信息" width="620px" @close="closeModal">
            <div class="grid gap-3 sm:grid-cols-2">
                <label class="flex flex-col gap-1 sm:col-span-2">
                    <span class="label !mb-0">项目名称</span>
                    <input v-model="info.name" class="field" placeholder="项目名称" />
                </label>
                <label class="flex flex-col gap-1">
                    <span class="label !mb-0">客户</span>
                    <input v-model="info.customer" class="field" />
                </label>
                <label class="flex flex-col gap-1">
                    <span class="label !mb-0">合同金额（万元）</span>
                    <input v-model="info.contract_amount" class="field" type="number" step="0.01" />
                </label>
                <label class="flex flex-col gap-1">
                    <span class="label !mb-0">计划开始</span>
                    <input v-model="info.plan_start" class="field" type="date" />
                </label>
                <label class="flex flex-col gap-1">
                    <span class="label !mb-0">计划结束</span>
                    <input v-model="info.plan_end" class="field" type="date" />
                </label>
                <label class="flex flex-col gap-1">
                    <span class="label !mb-0">预算（万元）</span>
                    <input v-model="info.budget" class="field" type="number" step="0.01" />
                </label>
                <label class="flex flex-col gap-1">
                    <span class="label !mb-0">人力预算（万元）</span>
                    <input v-model="info.labor_budget" class="field" type="number" step="0.01" />
                </label>
                <label class="flex flex-col gap-1">
                    <span class="label !mb-0">人力费率（元/工时）</span>
                    <input v-model="info.labor_rate" class="field" type="number" step="0.01" />
                </label>
                <label class="flex flex-col gap-1 sm:col-span-2">
                    <span class="label !mb-0">备注</span>
                    <input v-model="info.remark" class="field" />
                </label>
            </div>
            <p class="mt-3 text-[10.5px] leading-relaxed text-ink-faint">
                项目编号、名称、类型不可改（涉及历史关联）。留空的项目不会改动已有值。
            </p>
            <p v-if="modalError" class="rounded-md mt-3 border border-danger/30 bg-danger-soft/60 px-3 py-2 text-[12px] text-danger">{{ modalError }}</p>
            <template #footer>
                <button class="btn-quiet" type="button" @click="closeModal">取消</button>
                <button class="btn-solid" type="button" :disabled="saving" @click="saveInfo">{{ saving ? "保存中…" : "保存" }}</button>
            </template>
        </Modal>

        

        <Modal :open="modal === 'status'" title="修改项目状态" width="420px" @close="closeModal">
            <div class="grid grid-cols-2 gap-2">
                <button
                    v-for="s in PROJECT_STATUSES"
                    :key="s"
                    class="border px-3 py-2 text-[12.5px] transition"
                    :class="statusValue === s ? 'border-accent bg-accent text-white' : 'border-line bg-white text-ink-soft hover:border-accent/40'"
                    type="button"
                    @click="statusValue = s"
                >
                    {{ s }}
                </button>
            </div>
            <p class="mt-3 text-[10.5px] leading-relaxed text-ink-faint">
                状态由人工调整，任何阶段都可改；完成任务或改计划不会自动改状态。
            </p>
            <p v-if="modalError" class="rounded-md mt-3 border border-danger/30 bg-danger-soft/60 px-3 py-2 text-[12px] text-danger">{{ modalError }}</p>
            <template #footer>
                <button class="btn-quiet" type="button" @click="closeModal">取消</button>
                <button class="btn-solid" type="button" :disabled="saving" @click="run(() => updateProjectStatus(projectId, statusValue), '状态已更新')">
                    {{ saving ? "保存中…" : "保存" }}
                </button>
            </template>
        </Modal>

        <Modal :open="modal === 'risk'" title="标记风险标识" width="420px" @close="closeModal">
            <div class="grid grid-cols-2 gap-2">
                <button
                    v-for="f in RISK_FLAGS"
                    :key="f"
                    class="border px-3 py-2 text-[12.5px] transition"
                    :class="riskValue === f ? 'border-accent bg-accent text-white' : 'border-line bg-white text-ink-soft hover:border-accent/40'"
                    type="button"
                    @click="riskValue = f"
                >
                    {{ f }}
                </button>
                <button
                    class="border px-3 py-2 text-[12.5px] transition"
                    :class="riskValue === '' ? 'border-accent bg-accent text-white' : 'border-line bg-white text-ink-soft hover:border-accent/40'"
                    type="button"
                    @click="riskValue = ''"
                >
                    清除标记
                </button>
            </div>
            <p class="mt-3 text-[10.5px] leading-relaxed text-ink-faint">
                风险标识由部门经理人工判定，独立于风险清单，驾驶舱按它统计。
            </p>
            <p v-if="modalError" class="rounded-md mt-3 border border-danger/30 bg-danger-soft/60 px-3 py-2 text-[12px] text-danger">{{ modalError }}</p>
            <template #footer>
                <button class="btn-quiet" type="button" @click="closeModal">取消</button>
                <button class="btn-solid" type="button" :disabled="saving" @click="run(() => updateRiskFlag(projectId, riskValue), '风险标识已更新')">
                    {{ saving ? "保存中…" : "保存" }}
                </button>
            </template>
        </Modal>

        <Modal :open="modal === 'plan'" title="填写节点计划" width="640px" @close="closeModal">
            <p class="text-[11px] leading-relaxed text-ink-faint">
                按阶段一次性填计划完成日和合同要求完成日；已锁定的阶段置灰，改动要走变更单。
            </p>
            <table class="mt-3 w-full text-[12px]">
                <thead class="bg-paper text-left text-[10.5px] text-ink-faint uppercase">
                    <tr>
                        <th class="px-3 py-2 font-medium">阶段</th>
                        <th class="px-3 py-2 font-medium">计划完成</th>
                        <th class="px-3 py-2 font-medium">合同要求完成日</th>
                    </tr>
                </thead>
                <tbody class="divide-y divide-line">
                    <tr v-for="row in planRows" :key="row.id">
                        <td class="px-3 py-1.5 text-ink">
                            {{ row.stage }}
                            <span v-if="row.locked" class="ml-1 text-[10px] text-ink-faint">已锁</span>
                        </td>
                        <td class="px-3 py-1.5">
                            <input v-model="row.plan_due" class="field !py-1 !text-[12px]" type="date" :disabled="row.locked" />
                        </td>
                        <td class="px-3 py-1.5">
                            <input v-model="row.contract_due" class="field !py-1 !text-[12px]" type="date" :disabled="row.locked" />
                        </td>
                    </tr>
                </tbody>
            </table>
            <p v-if="modalError" class="rounded-md mt-3 border border-danger/30 bg-danger-soft/60 px-3 py-2 text-[12px] text-danger">{{ modalError }}</p>
            <template #footer>
                <button class="btn-quiet" type="button" @click="closeModal">取消</button>
                <button class="btn-solid" type="button" :disabled="saving" @click="savePlan">{{ saving ? "保存中…" : "保存计划" }}</button>
            </template>
        </Modal>

        <Modal :open="modal === 'exec'" title="项目配置" width="840px" @close="closeModal">
            <p class="text-[11px] leading-relaxed text-ink-faint">
                负责人留空时按任务类型的默认岗位，自动取该岗位加入最早的成员；手动选人则优先用手动设置。
                前置任务完成后，当前阶段直接下发，后续阶段会先生成待确认提议。只影响新建任务。
            </p>
            <div class="mt-3 flex flex-wrap items-center justify-between gap-2 rounded-md border border-line bg-paper/60 px-3 py-2">
                <span class="text-[11.5px] text-ink-soft">项目配置依据的合同文件</span>
                <a
                    class="btn-quiet !py-1 text-[11.5px] no-underline"
                    :href="projectContractURL(projectId)"
                    target="_blank"
                    rel="noreferrer"
                >
                    下载合同
                </a>
            </div>
            <p
                v-if="skipLocked"
                class="mt-3 rounded-md border border-amber-500/40 bg-amber-50 px-3 py-2 text-[11.5px] text-amber-800"
            >
                项目已启动，任务跳过配置已锁定，后续不再允许修改；执行方式与负责人仍可调整。
            </p>
            <div class="mt-3 flex items-center justify-between gap-3 border-t border-line pt-3">
                <span class="text-[11px] text-ink-faint">已跳过 {{ skippedCount }} 个任务</span>
                <label class="flex cursor-pointer items-center gap-2 text-[11.5px] text-ink-soft">
                    <input v-model="showSkipped" class="h-3.5 w-3.5" type="checkbox" />
                    显示已跳过的任务
                </label>
            </div>
            <p v-if="execLoading" class="mt-4 text-[12px] text-ink-faint">正在读取…</p>
            <p v-else-if="modalError" class="rounded-md mt-3 border border-danger/30 bg-danger-soft/60 px-3 py-2 text-[12px] text-danger">{{ modalError }}</p>
            <div v-else class="mt-3 max-h-[520px] space-y-3 overflow-y-auto pr-1">
                <section v-for="group in execGroups" :key="group.name">
                    <h4 class="text-[10.5px] tracking-[0.08em] text-ink-faint uppercase">{{ group.name }}</h4>
                    <ul class="rounded-lg mt-1 divide-y divide-line border border-line bg-white">
                        <li v-for="item in group.items" :key="item.code" class="flex items-center gap-3 px-3 py-2">
                            <div class="min-w-0 flex-1">
                                <p class="text-[12.5px] text-ink">
                                    {{ item.name }}
                                    <span class="ml-1 font-mono text-[10px] text-ink-faint">{{ item.code }}</span>
                                </p>
                                <p class="mt-0.5 truncate text-[10.5px] text-ink-faint">
                                    {{ item.skills.length ? "技能：" + item.skills.join("、") : "未绑定技能：自动执行时按任务描述产出 Markdown" }}
                                </p>
                                <p class="mt-0.5 text-[10.5px]">
                                    <span v-if="item.role_missing" class="text-danger">
                                        岗位缺人：{{ item.default_project_role }}
                                    </span>
                                    <span v-else-if="item.default_project_role" class="text-ink-faint">
                                        岗位：{{ item.default_project_role }}
                                        <template v-if="item.auto_owner_name"> · 自动：{{ item.auto_owner_name }}</template>
                                    </span>
                                    <span v-else class="text-ink-faint">未配置默认岗位</span>
                                    <button
                                        v-if="item.role_missing && isBoss"
                                        class="btn-ghost !px-1 !py-0 text-[10.5px] text-accent"
                                        type="button"
                                        @click="openPersonnel()"
                                    >
                                        去添加
                                    </button>
                                </p>
                                <p v-if="item.depends_on_names.length" class="mt-0.5 text-[10.5px] text-ink-faint">
                                    前置：{{ item.depends_on_names.join("、") }}
                                    <span class="ml-1 rounded border border-amber-500/40 bg-amber-50 px-1 py-0.5 text-[9.5px] text-amber-700">
                                        前置依赖
                                    </span>
                                </p>
                            </div>
                            <label class="flex shrink-0 items-center gap-1 text-[11.5px] text-ink-soft" :class="{ 'opacity-60': skipLocked }">
                                <input v-model="item.skip" type="checkbox" :disabled="skipLocked" />
                                跳过
                            </label>
                            <select v-model="item.mode" class="field !w-auto !py-1 !text-[12px]" :disabled="item.skip">
                                <option value="agent">自动执行</option>
                                <option value="human">人机协同</option>
                            </select>
                            <select v-model="item.owner_id" class="field !w-auto !py-1 !text-[12px]" :disabled="item.skip">
                                <option value="">
                                    {{ item.role_missing
                                        ? `岗位缺人：${item.default_project_role}`
                                        : item.default_project_role
                                            ? `自动（${item.auto_owner_name || item.default_project_role}）`
                                            : "自动派单" }}
                                </option>
                                <option v-for="m in execMembers" :key="m.id" :value="m.id">
                                    {{ m.name }}（{{ m.project_role }}）
                                </option>
                            </select>
                        </li>
                    </ul>
                </section>
            </div>
            <template #footer>
                <button class="btn-quiet" type="button" @click="closeModal">取消</button>
                <button class="btn-solid" type="button" :disabled="execSaving || execLoading" @click="saveExecConfig">
                    {{ execSaving ? "保存中…" : "保存配置" }}
                </button>
            </template>
        </Modal>
        <Modal :open="modal === 'ms'" title="节点计划" width="560px" @close="closeModal">
            <p class="text-[11px] text-ink-faint">
                阶段「{{ msTarget?.stage }}」· 里程碑「{{ msTarget?.name }}」
            </p>
            <div class="mt-3 grid gap-3 sm:grid-cols-2">
                <label class="flex flex-col gap-1">
                    <span class="label !mb-0">里程碑状态</span>
                    <select v-model="msForm.status" class="field">
                        <option v-for="s in ['未开始', '进行中', '已完成', '已延期', '不适用']" :key="s" :value="s">{{ s }}</option>
                    </select>
                </label>
                <label class="flex flex-col gap-1">
                    <span class="label !mb-0">实际完成</span>
                    <input v-model="msForm.actual_done" class="field" type="date" />
                </label>
                <label class="flex flex-col gap-1">
                    <span class="label !mb-0">计划完成</span>
                    <input v-model="msForm.plan_due" class="field" type="date" />
                </label>
                <label class="flex flex-col gap-1">
                    <span class="label !mb-0">合同要求完成日</span>
                    <input v-model="msForm.contract_due" class="field" type="date" />
                </label>
                <label class="flex flex-col gap-1">
                    <span class="label !mb-0">评审人</span>
                    <input v-model="msForm.reviewer" class="field" />
                </label>
                <label class="flex flex-col gap-1">
                    <span class="label !mb-0">评审日期</span>
                    <input v-model="msForm.review_date" class="field" type="date" />
                </label>
            </div>
            <p class="mt-3 text-[10.5px] leading-relaxed text-ink-faint">
                把状态改成「进行中」后，项目当前阶段会自动推进到该阶段。
            </p>
            <p v-if="modalError" class="rounded-md mt-3 border border-danger/30 bg-danger-soft/60 px-3 py-2 text-[12px] text-danger">{{ modalError }}</p>
            <template #footer>
                <button class="btn-quiet" type="button" @click="closeModal">取消</button>
                <button class="btn-solid" type="button" :disabled="saving" @click="saveMilestone">{{ saving ? "保存中…" : "保存" }}</button>
            </template>
        </Modal>

        <Modal :open="modal === 'task'" title="下发任务" width="640px" @close="closeModal">
            <TaskFormFields
                :model="taskForm"
                :stages="stageOptions"
                :members="activeMembers"
                :skills="skillOptions"
                :task-types="visibleTaskTypes"
                :task-type-stages="taskTypeStageMap"
                :contracts="contractOptions"
                :contract-linked="!!project?.contract_instance_id"
                :contract-code="project?.code || ''"
                :approval-needed="project?.source === '钉钉审批'"
                :show-task-type="true"
                owner-required
            />
            <p v-if="contractLoading" class="mt-2 text-[10.5px] text-ink-faint">正在读取钉钉合同签订单…</p>
            <p v-if="modalError" class="rounded-md mt-3 border border-danger/30 bg-danger-soft/60 px-3 py-2 text-[12px] text-danger">{{ modalError }}</p>
            <template #footer>
                <button class="btn-quiet" type="button" @click="closeModal">取消</button>
                <button class="btn-solid" type="button" :disabled="saving" @click="saveTask">{{ saving ? "下发中…" : "下发任务" }}</button>
            </template>
        </Modal>

        <Modal :open="modal === 'personnel'" title="项目人员" width="760px" @close="closeModal">
            <p class="text-[11px] leading-relaxed text-ink-faint">
                按岗位分配人员，一个人只能属于一个岗位。项目经理可多人，需要指定一位主项目经理。
                移除还有未完成任务的人时，保存会被拒绝。
            </p>
            <input
                v-model="personnelQuery"
                class="field mt-3 !py-1.5 !text-[12.5px]"
                placeholder="搜索姓名 / 部门 / 职位"
                type="text"
            />
            <div v-if="personnelQuery.trim()" class="rounded-lg mt-2 border border-line bg-paper/60 p-2">
                <p class="text-[10.5px] text-ink-faint">
                    搜索结果 {{ searchResults.length }} 人
                    <span v-if="!searchResults.length">· 没有匹配的人</span>
                </p>
                <ul v-if="searchResults.length" class="mt-1 max-h-[220px] space-y-1 overflow-y-auto">
                    <li
                        v-for="c in searchResults"
                        :key="c.id"
                        class="flex items-center gap-2 rounded border border-line bg-white px-2 py-1"
                    >
                        <span class="min-w-0 flex-1 truncate text-[12px] text-ink">
                            {{ c.name }}
                            <span class="text-[10.5px] text-ink-faint">
                                {{ c.dept }} · {{ c.title || c.job_type }}
                            </span>
                        </span>
                        <span v-if="c.status === '已退出'" class="shrink-0 text-[10px] text-ink-faint">已退出</span>
                        <span v-else-if="currentRoleOf(c.id)" class="shrink-0 text-[10px] text-accent">
                            当前：{{ currentRoleOf(c.id) }}
                        </span>
                        <select
                            class="field !w-[112px] !py-0.5 !text-[11px]"
                            :value="currentRoleOf(c.id)"
                            @change="assignFromSearch(c.id, $event)"
                        >
                            <option value="">不参与</option>
                            <option v-for="role in PROJECT_ROLES" :key="role" :value="role">{{ role }}</option>
                        </select>
                    </li>
                </ul>
            </div>
            <p v-if="personnelLoading" class="mt-4 text-[12px] text-ink-faint">正在读取…</p>
            <div v-else class="mt-3 grid gap-3 sm:grid-cols-2">
                <section
                    v-for="role in PROJECT_ROLES"
                    :key="role"
                    class="rounded-lg border border-line bg-white p-3"
                >
                    <header class="flex items-center justify-between">
                        <h4 class="text-[12.5px] font-medium text-ink">{{ role }}</h4>
                        <span class="text-[10.5px] text-ink-faint">{{ personnel[role].length }} 人</span>
                    </header>
                    <ul v-if="personnel[role].length" class="mt-2 flex flex-wrap gap-1.5">
                        <li
                            v-for="id in personnel[role]"
                            :key="id"
                            class="flex items-center gap-1 border border-line bg-paper px-1.5 py-0.5 text-[11.5px] text-ink-soft"
                        >
                            <span>{{ personName(id) }}</span>
                            <label
                                v-if="role === '项目经理'"
                                class="flex items-center gap-0.5 text-[10px] text-ink-faint"
                                title="主项目经理"
                            >
                                <input
                                    :checked="primaryManagerId === id"
                                    type="radio"
                                    @change="setPrimaryManager(id)"
                                />
                                主
                            </label>
                            <button
                                class="text-ink-faint hover:text-danger"
                                type="button"
                                @click="removePersonnel(role, id)"
                            >×</button>
                        </li>
                    </ul>
                    <p v-else class="mt-2 text-[11px] text-ink-faint">还没有人</p>
                    <select class="field mt-2 !py-1 !text-[12px]" @change="addPersonnel(role, $event)">
                        <option value="">+ 添加{{ role }}</option>
                        <option v-for="c in availableFor(role)" :key="c.id" :value="c.id">
                            {{ candidateLabel(c) }}
                        </option>
                    </select>
                </section>
            </div>
            <p v-if="modalError" class="rounded-md mt-3 border border-danger/30 bg-danger-soft/60 px-3 py-2 text-[12px] text-danger">{{ modalError }}</p>
            <template #footer>
                <button class="btn-quiet" type="button" @click="closeModal">取消</button>
                <button class="btn-solid" type="button" :disabled="saving || personnelLoading" @click="savePersonnel">
                    {{ saving ? "保存中…" : "保存人员" }}
                </button>
            </template>
        </Modal>

        <Modal :open="modal === 'riskitem'" :title="riskForm.id ? '编辑风险' : '登记风险'" width="620px" @close="closeModal">
            <RiskFormFields :model="riskForm" :members="activeMembers" :show-status="!!riskForm.id" />
            <p class="mt-2 text-[10.5px] leading-relaxed text-ink-faint">
                风险只做登记与跟踪，不删除；解决后保留记录。已解决的风险只有部门经理可以重开。
            </p>
            <p v-if="modalError" class="rounded-md mt-3 border border-danger/30 bg-danger-soft/60 px-3 py-2 text-[12px] text-danger">{{ modalError }}</p>
            <template #footer>
                <button class="btn-quiet" type="button" @click="closeModal">取消</button>
                <button class="btn-solid" type="button" :disabled="saving" @click="saveRisk">
                    {{ saving ? "保存中…" : riskForm.id ? "保存" : "登记" }}
                </button>
            </template>
        </Modal>

        <ChangeCreateModal
            :open="changeOpen"
            :project-id="projectId"
            :initial-budget="project?.budget === null || project?.budget === undefined ? '' : String(project.budget)"
            :initial-plan-end="fmtDate(project?.plan_end)"
            @close="changeOpen = false"
            @created="load()"
        />

        <ChangeDetailModal
            :open="changeDetailOpen"
            :change="changeDetailItem"
            :show-project-link="false"
            @close="changeDetailOpen = false"
        />

        <ConfirmDialog
            :open="deleteOpen"
            title="删除项目"
            :message="`删除后项目不再出现在列表里，任务、工时、风险等数据会保留但无法访问。确定删除「${project?.name ?? ''}」吗？`"
            confirm-text="删除"
            cancel-text="取消"
            tone="danger"
            @confirm="confirmDeleteProject"
            @cancel="deleteOpen = false"
        />

        <ProjectStartConfirmModal
            :open="!!startConfirmDecision"
            :project-id="projectId"
            :project-name="project?.name || ''"
            :busy="startConfirmBusy"
            @close="startConfirmDecision = null"
            @confirm="confirmProjectStart"
        />

        <FilePreview
            :open="planPreviewOpen"
            :name="detail?.plan?.file_name || ''"
            :size="detail?.plan?.size"
            :file-url="projectPlanURL(projectId)"
            :preview-endpoint="planPreviewEndpoint"
            @close="planPreviewOpen = false"
        />
    </section>
</template>



