<script setup lang="ts">
/** 任务详情。调用时机：从任务卡片进入；描述 / 验收 / 技能执行 / 产出 / 工时确认 / 时间线。 */
import { computed, onMounted, onUnmounted, ref } from "vue";
import { useRoute, useRouter } from "vue-router";

import {
    artifactURL,
    completeMyTask,
    confirmTaskArtifact,
    confirmTaskReview,
    createSubtask,
    createTaskPackage,
    deleteMyTask,
    deleteSubtask,
    deleteTaskPackage,
    dismissTaskRestart,
    generateTaskPackages,
    getMyTask,
    getTaskAssist,
    getTimesheet,
    listSkillInputs,
    listSkills,
    listTaskPackages,
    priorityTone,
    restartTask,
    setTaskExecutionMode,
    skillInputFileURL,
    startTask,
    taskPackageExportURL,
    taskAssistFileURL,
    taskTone,
    updateMyTask,
    updateMyTaskStatus,
    updateMyTaskRepo,
    updateSubtask,
    updateTaskPackage,
    uploadArtifact,
    artifactPreviewURL,
    templatePreviewURL,
    type BoardTask,
    type SkillInputList,
    type SkillItem,
    type Subtask,
    type TaskArtifact,
    type TaskAssist,
    type TaskEvent,
    type TaskPackage,
    type TaskPackageAcceptance,
    type TaskPackageStep,
    type TaskReview,
    type TimesheetInfo,
} from "@/@api/tasks";
import { getProject } from "@/@api/projects";
import { getMcpManifest, type McpManifest } from "@/@api/mcp";
import { getTaskApproval, type TaskApproval } from "@/@api/approvals";
import { retryTaskArchive } from "@/@api/agents";
import { useAuth } from "@/store/auth";
import { useChatDock } from "@/composables/useChatDock";
import SkillInputModal from "@/components/task/SkillInputModal.vue";
import TaskFormFields from "@/components/task/TaskFormFields.vue";
import FilePreview from "@/components/file/FilePreview.vue";
import { emptyTaskForm, type MemberOption, type TaskFormModel } from "@/components/task/types";
import ConfirmDialog from "@/components/ui/ConfirmDialog.vue";
import Modal from "@/components/ui/Modal.vue";
import { useToast } from "@/composables/useToast";
import { fmtDate, relativeTime } from "@/utils/project";

const route = useRoute();
const router = useRouter();

const toast = useToast();
const auth = useAuth();
const loading = ref(true);
const error = ref("");
const task = ref<BoardTask | null>(null);
const events = ref<TaskEvent[]>([]);
const artifacts = ref<TaskArtifact[]>([]);
const skillsBase = ref("");
const templateName = ref("");
const subtasks = ref<Subtask[]>([]);
const newSubtask = ref("");
const subtaskBusy = ref(false);
const completeWarnOpen = ref(false);
const delayConfirmOpen = ref(false);
const subtaskDeleteOpen = ref(false);
const subtaskDeleteTarget = ref<Subtask | null>(null);
const approval = ref<TaskApproval | null>(null);
const review = ref<TaskReview | null>(null);
const canReview = ref(false);
const reviewComments = ref("");
const reviewSaving = ref(false);
const canEdit = ref(false);
const canDelete = ref(false);
const canOperate = ref(false);
const isOwner = ref(false);
const deleteOpen = ref(false);
const deleting = ref(false);
const skillInputs = ref<SkillInputList | null>(null);
const skillModalOpen = ref(false);
const executorSaving = ref(false);
const archiveSaving = ref(false);
const confirming = ref("");
const restartBusy = ref(false);
const previewOpen = ref(false);
const previewArtifact = ref<TaskArtifact | null>(null);
const previewEndpoint = ref("");
const reworkOpen = ref(false);
const templatePreviewOpen = ref(false);
const templatePreviewEndpoint = ref("");
const dock = useChatDock();

const modal = ref("");
const saving = ref(false);
const modalError = ref("");

const completeForm = ref({ summary: "" });
const editForm = ref<TaskFormModel>(emptyTaskForm());
const skills = ref<SkillItem[]>([]);
const projectStages = ref<string[]>([]);
const projectMembers = ref<MemberOption[]>([]);

// 开发任务包（TT18 编码 / TT19 自测试）
const packages = ref<TaskPackage[]>([]);
const packageBusy = ref(false);
const packageExpanded = ref<Record<string, boolean>>({});
const newPackageName = ref("");
const newPackagePath = ref("");

// 智能核对：TT34 采购任务的辅助任务（不进入产出）
const ASSIST_KIND = "procurement_review";
const assist = ref<TaskAssist | null>(null);
let assistTimer: number | undefined;

const supportsAssist = computed(() => task.value?.task_type_code === "TT34");
const assistStatusTone = computed(() => {
    switch (assist.value?.status) {
        case "已完成":
            return "border-emerald-600/30 bg-emerald-50 text-emerald-700";
        case "失败":
            return "border-danger/30 bg-danger-soft text-danger";
        case "执行中":
            return "border-blue-500/30 bg-blue-50 text-blue-700";
        default:
            return "border-amber-500/40 bg-amber-50 text-amber-700";
    }
});
const assistConclusion = computed(() => {
    const summary = assist.value?.summary ?? {};
    const conclusion = typeof summary.conclusion === "string" ? summary.conclusion.trim() : "";
    if (conclusion) return conclusion;
    const status = typeof summary.status === "string" ? summary.status.trim() : "";
    if (status) return status;
    return assist.value?.result_file_name ?? "";
});
const assistHints = computed<string[]>(() => {
    const summary = assist.value?.summary;
    if (!summary) return [];
    const out: string[] = [];
    for (const key of ["pending", "tips", "notes", "message", "warnings"]) {
        const value = summary[key];
        if (Array.isArray(value)) {
            for (const item of value) {
                if (typeof item === "string" && item.trim()) out.push(item.trim());
            }
        } else if (typeof value === "string" && value.trim()) {
            out.push(value.trim());
        }
    }
    return out;
});

const supportsPackages = computed(
    () => task.value?.task_type_code === "TT18" || task.value?.task_type_code === "TT19",
);
const canEditPackages = computed(() => isOwner.value || canEdit.value);
const canBindRepo = computed(() => supportsPackages.value && (isOwner.value || canEdit.value));
const packagePassed = computed(() => packages.value.filter((p) => p.status === "已通过").length);
const repoUrl = ref("");
const repoBranch = ref("main");
const projectCode = ref("");
const repoForm = ref({ repo_url: "", default_branch: "main" });
const repoSaving = ref(false);
const mcpManifest = ref<McpManifest | null>(null);
const mcpManifestLoading = ref(false);
const mcpManifestError = ref("");
const mcpManifestCopied = ref(false);
const mcpManifestText = computed(() => (mcpManifest.value ? JSON.stringify(mcpManifest.value, null, 2) : ""));

const timesheet = ref<TimesheetInfo | null>(null);
const timesheetDetailOpen = ref(false);
const uploading = ref(false);

const taskId = computed(() => String(route.params.id));
const openSkillRequest = computed(
    () => skillInputs.value?.requests.find((item) => item.status === "待补充") ?? null,
);
const latestInputRequest = computed(
    () => skillInputs.value?.requests.find((item) => item.status === "已提交") ?? null,
);
const latestInputFiles = computed(
    () => (latestInputRequest.value?.files ?? []).filter((file) => !file.deleted),
);
const agentEnabled = computed(() => (task.value?.execution_mode || (task.value?.executor_actor_id ? "agent" : "human")) === "agent");
const bookedRows = computed(() => {
    const booked = timesheet.value?.booked ?? {};
    return Object.entries(booked)
        .map(([date, hours]) => ({ date, hours: Number(hours) || 0 }))
        .sort((a, b) => b.date.localeCompare(a.date));
});
const bookedTotal = computed(() => bookedRows.value.reduce((sum, row) => sum + row.hours, 0));
interface ReviewBlock {
    label: string;
    text: string;
}

const REVIEW_MARKER = /^(?:[（(](\d{1,2})[)）]|(\d{1,2})）|(\d{1,2})[.、]|([①②③④⑤⑥⑦⑧⑨⑩]))\s*/;

function reviewMarkerLabel(match: RegExpMatchArray): string {
    if (match[1]) return match[1];
    if (match[2]) return match[2];
    if (match[3]) return match[3];
    if (match[4]) return String("①②③④⑤⑥⑦⑧⑨⑩".indexOf(match[4]) + 1);
    return "";
}

const reviewBlocks = computed<ReviewBlock[]>(() => {
    const text = (review.value?.comments || task.value?.executor_feedback || "").trim();
    if (!text) return [];
    let parts = text
        .split(/\r?\n/)
        .map((line) => line.trim())
        .filter(Boolean);
    if (parts.length <= 1) {
        parts = text
            .replace(/(\d{1,2}）)/g, "\n$1")
            .replace(/([（(]\d{1,2}[)）])/g, "\n$1")
            .replace(/([①②③④⑤⑥⑦⑧⑨⑩])/g, "\n$1")
            .replace(/\s+(?=\d{1,2}[.、]\s)/g, "\n")
            .split(/\n+/)
            .map((line) => line.trim())
            .filter(Boolean);
    }
    return parts
        .map((raw) => {
            const match = raw.match(REVIEW_MARKER);
            return {
                label: match ? reviewMarkerLabel(match) : "",
                text: raw.replace(REVIEW_MARKER, "").trim(),
            };
        })
        .filter((item) => item.text);
});

const typeSkillNames = computed(
    () => task.value?.skills.filter((s) => s.source === "type").map((s) => s.name) ?? [],
);

const reviewStatusText = computed(() => {
    const status = task.value?.review_status ?? "";
    if (status === "待复核") return "复核中";
    if (status === "待确认") {
        return review.value?.verdict === "通过" ? "复核通过，待确认" : "复核未通过，待确认";
    }
    if (status === "通过") return "复核通过";
    if (status === "返工") return "返工中";
    if (status === "" && task.value?.executor_feedback) return "返工中";
    return "";
});

const reviewTone = computed(() => {
    const status = task.value?.review_status ?? "";
    if (status === "通过") return "border-emerald-600/30 bg-emerald-50 text-emerald-700";
    if (status === "待确认") return "border-amber-500/40 bg-amber-50 text-amber-700";
    if (status === "返工") return "border-danger/40 bg-danger-soft text-danger";
    return "border-line bg-paper text-ink-soft";
});
const subtaskDone = computed(() => subtasks.value.filter((s) => s.done).length);
const subtaskPending = computed(() => subtasks.value.length - subtaskDone.value);
const isRunning = computed(() => task.value?.status === "进行中");
/** 本次执行上传的产出（完成任务时只归档这些）。 */
const currentArtifacts = computed(() =>
    artifacts.value.filter((a) => a.attempt === (task.value?.attempt_count ?? 0)),
);
const reusablePlanArtifact = computed(() => {
    if (!task.value) return null;
    const isPlan = task.value.task_type_code === "TT01" || task.value.task_type === "项目策划" || task.value.name === "项目策划";
    if (!isPlan) return null;
    const hasCurrent = currentArtifacts.value.some((a) => a.name.toLowerCase().endsWith(".docx"));
    if (hasCurrent) return null;
    const prev = artifacts.value
        .filter((a) => a.name.toLowerCase().endsWith(".docx") && a.attempt !== (task.value?.attempt_count ?? 0))
        .sort((a, b) => (b.attempt - a.attempt) || String(b.created_at || "").localeCompare(String(a.created_at || "")));
    return prev[0] ?? null;
});

const approvalLocked = computed(() => {
    if (task.value?.task_type !== "项目策划") return false;
    const node = task.value?.approval_node_name || "";
    return node.startsWith("03") || node.startsWith("04") || node.startsWith("05");
});

const canConfirmArtifacts = computed(
    () => isOwner.value && !approvalLocked.value && task.value?.review_status === "通过",
);

const pendingArtifacts = computed(() =>
    currentArtifacts.value.filter((a) => {
        if (a.storage === "filemanage" || a.confirm_status === "已确认") return false;
        if (a.confirm_status === "阶段产出") return false;
        return ["", "待确认", "待上传", "上传中", "失败"].includes(a.confirm_status ?? "");
    }),
);

/** 有产出正在上传时，禁止退回返工，避免上传中被作废。 */
const artifactsUploading = computed(() =>
    pendingArtifacts.value.some((a) => a.confirm_status === "待上传" || a.confirm_status === "上传中"),
);

const inputRequirements = computed(() => task.value?.input_requirements ?? []);

function inputRequirementLabel(status: string): string {
    switch (status) {
        case "provided":
            return "已提供";
        case "pending":
            return "待上传";
        case "waiting":
            return "等待上游";
        case "skipped":
            return "已跳过";
        default:
            return "可选";
    }
}

function inputRequirementTone(status: string): string {
    switch (status) {
        case "provided":
            return "border-emerald-600/30 bg-emerald-50 text-emerald-700";
        case "pending":
            return "border-amber-500/40 bg-amber-50 text-amber-700";
        case "waiting":
            return "border-danger/30 bg-danger-soft text-danger";
        case "skipped":
            return "border-line bg-paper text-ink-soft";
        default:
            return "border-line bg-paper text-ink-soft";
    }
}

function inputAcceptText(accept?: string[]): string {
    if (!accept?.length) return "";
    return accept.map((ext) => ext.replace(/^\./, "")).join("/");
}

/** 阶段产出：补充输入前的中间文件，只供下载，不参与复核/确认。 */
const stageArtifacts = computed(() =>
    currentArtifacts.value.filter((a) => a.confirm_status === "阶段产出"),
);

const confirmedArtifacts = computed(() =>
    artifacts.value.filter((a) => a.storage === "filemanage" || a.confirm_status === "已确认"),
);

function confirmStatusText(a: TaskArtifact): string {
    switch (a.confirm_status) {
        case "待确认":
            return "待确认";
        case "待上传":
            return "待上传";
        case "上传中":
            return "上传中";
        case "已确认":
            return "已确认";
        case "失败":
            return a.confirm_error ? `上传失败：${a.confirm_error}` : "上传失败";
        default:
            return "";
    }
}

function confirmStatusTone(a: TaskArtifact): string {
    if (a.confirm_status === "已确认") return "border-emerald-600/30 bg-emerald-50 text-emerald-700";
    if (a.confirm_status === "失败") return "border-danger/30 bg-danger-soft text-danger";
    if (a.confirm_status === "待确认" || a.confirm_status === "待上传" || a.confirm_status === "上传中") {
        return "border-amber-500/40 bg-amber-50 text-amber-700";
    }
    return "border-line bg-paper text-ink-soft";
}

/** 时间显示成 11-20 14:30。 */
function fmtTime(value?: string | null): string {
    if (!value) return "";
    const d = new Date(value);
    if (Number.isNaN(d.getTime())) return "";
    const pad = (n: number) => String(n).padStart(2, "0");
    return `${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

/** 线上技能库的技能详情页。 */
function skillUrl(name: string): string {
    const base = skillsBase.value.replace(/\/+$/, "");
    return `${base}/skills/${encodeURIComponent(name)}`;
}

// 时间线按「第 N 次执行」分组（事件按时间倒序，分组保持倒序）
const eventGroups = computed(() => {
    const groups: { attempt: number; items: TaskEvent[] }[] = [];
    for (const e of events.value) {
        const last = groups[groups.length - 1];
        if (last && last.attempt === e.attempt) last.items.push(e);
        else groups.push({ attempt: e.attempt, items: [e] });
    }
    return groups;
});

async function load(silent = false): Promise<void> {
    if (!silent) loading.value = true;
    error.value = "";
    try {
        const data = await getMyTask(taskId.value);
        task.value = data.task;
        events.value = data.events;
        artifacts.value = data.artifacts;
        skillsBase.value = data.skills_base || "";
        templateName.value = data.template_name || "";
        subtasks.value = data.subtasks ?? [];
        review.value = data.review;
        canReview.value = data.can_review;
        canEdit.value = data.can_edit;
        canDelete.value = data.can_delete;
        canOperate.value = data.can_operate;
        isOwner.value = data.is_owner;
        repoUrl.value = data.repo_url || "";
        repoBranch.value = data.default_branch || "main";
        projectCode.value = data.project_code || "";
        if (supportsPackages.value && !mcpManifest.value && !mcpManifestLoading.value) {
            void loadMcpManifest();
        }
        await loadPackages();
        await loadAssist();
        try {
            skillInputs.value = await listSkillInputs(taskId.value);
        } catch {
            skillInputs.value = null;
        }
        if (!silent) await loadTimesheet();
        if (data.task.approval_instance_id) {
            try {
                const info = await getTaskApproval(taskId.value);
                approval.value = info;
                if (info?.finalized) {
                    await load(true);
                } else if (info?.finalize_error) {
                    toast.error(`审批已通过但任务收尾失败：${info.finalize_error}`);
                }
            } catch {
                approval.value = null;
            }
        } else {
            approval.value = null;
        }
    } catch (err) {
        if (!silent) error.value = err instanceof Error ? err.message : "加载失败";
    } finally {
        if (!silent) loading.value = false;
    }
}

async function loadTimesheet(): Promise<void> {
    try {
        timesheet.value = await getTimesheet(taskId.value);
    } catch {
        timesheet.value = null;
    }
}

async function changeStatus(status: string): Promise<void> {
    try {
        await updateMyTaskStatus(taskId.value, status);
        toast.success(`状态已更新为「${status}」`);
        await load();
    } catch (err) {
        toast.error(err instanceof Error ? err.message : "更新状态失败");
    }
}

// 进展只由 agent 通过 skill 记录，页面不提供手动录入

/** 开始执行：第一次开始、延期后继续、已完成后重新打开都走这里。 */

function openRepo(): void {
    repoForm.value = { repo_url: repoUrl.value, default_branch: repoBranch.value || "main" };
    modalError.value = "";
    modal.value = "repo";
}

async function saveRepo(): Promise<void> {
    const repoURL = repoForm.value.repo_url.trim();
    if (!repoURL) {
        modalError.value = "请填写仓库地址";
        return;
    }
    repoSaving.value = true;
    modalError.value = "";
    try {
        await updateMyTaskRepo(taskId.value, {
            repo_url: repoURL,
            default_branch: repoForm.value.default_branch.trim() || "main",
        });
        toast.success("代码仓库已保存");
        modal.value = "";
        await load(true);
    } catch (err) {
        modalError.value = err instanceof Error ? err.message : "保存失败";
    } finally {
        repoSaving.value = false;
    }
}

async function startRun(): Promise<void> {
    try {
        const result = await startTask(taskId.value);
        toast.success(
            result.reopen
                ? `任务已重新打开，开始第 ${result.attempt} 次执行`
                : `已开始第 ${result.attempt} 次执行`,
        );
        await load();
    } catch (err) {
        toast.error(err instanceof Error ? err.message : "开始执行失败");
    }
}

/** 上传产出。 */
async function onUploadArtifact(event: Event): Promise<void> {
    const input = event.target as HTMLInputElement;
    const file = input.files?.[0];
    if (!file) return;
    uploading.value = true;
    try {
        const art = await uploadArtifact(taskId.value, file);
        toast.success(`产出已上传：${art.name}（归档到 ${art.folder}）`);
        await load();
    } catch (err) {
        toast.error(err instanceof Error ? err.message : "上传失败");
    } finally {
        uploading.value = false;
        input.value = "";
    }
}

function pickArtifact(): void {
    (document.getElementById("artifact-file") as HTMLInputElement | null)?.click();
}

async function addSubtask(): Promise<void> {
    const title = newSubtask.value.trim();
    if (!title || subtaskBusy.value) return;
    subtaskBusy.value = true;
    try {
        const sub = await createSubtask(taskId.value, title);
        subtasks.value = [...subtasks.value, sub];
        newSubtask.value = "";
    } catch (err) {
        toast.error(err instanceof Error ? err.message : "添加子任务失败");
    } finally {
        subtaskBusy.value = false;
    }
}

async function toggleSubtask(sub: Subtask): Promise<void> {
    if (subtaskBusy.value) return;
    subtaskBusy.value = true;
    try {
        const updated = await updateSubtask(taskId.value, sub.id, { done: !sub.done });
        subtasks.value = subtasks.value.map((s) => (s.id === sub.id ? updated : s));
    } catch (err) {
        toast.error(err instanceof Error ? err.message : "更新子任务失败");
    } finally {
        subtaskBusy.value = false;
    }
}

function askRemoveSubtask(sub: Subtask): void {
    subtaskDeleteTarget.value = sub;
    subtaskDeleteOpen.value = true;
}

async function removeSubtask(): Promise<void> {
    const sub = subtaskDeleteTarget.value;
    if (!sub || subtaskBusy.value) return;
    subtaskBusy.value = true;
    try {
        await deleteSubtask(taskId.value, sub.id);
        subtasks.value = subtasks.value.filter((s) => s.id !== sub.id);
        toast.success("子任务已删除");
    } catch (err) {
        toast.error(err instanceof Error ? err.message : "删除子任务失败");
    } finally {
        subtaskBusy.value = false;
        subtaskDeleteOpen.value = false;
        subtaskDeleteTarget.value = null;
    }
}

async function deleteTask(): Promise<void> {
    const current = task.value;
    if (!current || deleting.value) return;
    deleting.value = true;
    try {
        await deleteMyTask(current.id);
        toast.success("任务已删除");
        deleteOpen.value = false;
        await router.push(`/projects/${current.project_id}`);
    } catch (err) {
        toast.error(err instanceof Error ? err.message : "删除任务失败");
        deleteOpen.value = false;
    } finally {
        deleting.value = false;
    }
}

async function loadMcpManifest(): Promise<void> {
    if (mcpManifestLoading.value) return;
    mcpManifestLoading.value = true;
    mcpManifestError.value = "";
    try {
        mcpManifest.value = await getMcpManifest();
    } catch (err) {
        mcpManifestError.value = err instanceof Error ? err.message : "读取 MCP 连接清单失败";
    } finally {
        mcpManifestLoading.value = false;
    }
}

async function copyMcpManifest(): Promise<void> {
    if (!mcpManifestText.value) return;
    try {
        await navigator.clipboard.writeText(mcpManifestText.value);
        mcpManifestCopied.value = true;
        window.setTimeout(() => (mcpManifestCopied.value = false), 2000);
    } catch {
        toast.error("浏览器不允许写剪贴板，请手动选中复制");
    }
}

async function loadPackages(): Promise<void> {
    if (!task.value) {
        packages.value = [];
        return;
    }
    if (task.value.task_type_code !== "TT18" && task.value.task_type_code !== "TT19") {
        packages.value = [];
        return;
    }
    try {
        const data = await listTaskPackages(taskId.value);
        packages.value = data.items ?? [];
    } catch {
        packages.value = [];
    }
}

function stopAssistPoll(): void {
    if (assistTimer) {
        window.clearTimeout(assistTimer);
        assistTimer = undefined;
    }
}

/** 读取最新一条智能核对；待执行/执行中每 4 秒轮询，完成后停止。 */
async function loadAssist(): Promise<void> {
    stopAssistPoll();
    if (!supportsAssist.value) {
        assist.value = null;
        return;
    }
    try {
        const data = await getTaskAssist(taskId.value, ASSIST_KIND);
        assist.value = data;
        if (data.status === "待执行" || data.status === "执行中") {
            assistTimer = window.setTimeout(() => {
                void loadAssist();
            }, 4000);
        }
    } catch {
        // 首次到达前接口返回 404；保留已有的最新结果，避免轮询抖动时区块闪空。
        if (!assist.value) assist.value = null;
    }
}

function togglePackageExpanded(id: string): void {
    packageExpanded.value = { ...packageExpanded.value, [id]: !packageExpanded.value[id] };
}

async function addPackage(): Promise<void> {
    const name = newPackageName.value.trim();
    if (!name || packageBusy.value) return;
    packageBusy.value = true;
    try {
        const pkg = await createTaskPackage(taskId.value, {
            module_name: name,
            module_path: newPackagePath.value.trim(),
        });
        packages.value = [...packages.value, pkg];
        newPackageName.value = "";
        newPackagePath.value = "";
        toast.success("已新增任务包");
    } catch (err) {
        toast.error(err instanceof Error ? err.message : "新增任务包失败");
    } finally {
        packageBusy.value = false;
    }
}

async function generatePackages(): Promise<void> {
    if (packageBusy.value) return;
    if (packages.value.length && !window.confirm("已存在任务包，重新拆解会覆盖现有任务包，继续？")) {
        return;
    }
    packageBusy.value = true;
    try {
        const data = await generateTaskPackages(taskId.value, packages.value.length > 0);
        packages.value = data.items ?? [];
        toast.success(`已拆解出 ${data.total} 个模块任务包`);
    } catch (err) {
        toast.error(err instanceof Error ? err.message : "自动拆解失败");
    } finally {
        packageBusy.value = false;
    }
}

async function patchPackage(
    pkg: TaskPackage,
    payload: Parameters<typeof updateTaskPackage>[2],
): Promise<void> {
    if (packageBusy.value) return;
    packageBusy.value = true;
    try {
        const updated = await updateTaskPackage(taskId.value, pkg.id, payload);
        packages.value = packages.value.map((item) => (item.id === updated.id ? updated : item));
    } catch (err) {
        toast.error(err instanceof Error ? err.message : "更新任务包失败");
    } finally {
        packageBusy.value = false;
    }
}

function packageAcceptance(pkg: TaskPackage): TaskPackageAcceptance[] {
    return Array.isArray(pkg.acceptance) ? pkg.acceptance : [];
}

function packageSteps(pkg: TaskPackage): TaskPackageStep[] {
    return Array.isArray(pkg.steps) ? pkg.steps : [];
}

function togglePackageAcceptance(pkg: TaskPackage, index: number): void {
    const items = packageAcceptance(pkg).map((item, i) =>
        i === index ? { ...item, done: !item.done } : item,
    );
    void patchPackage(pkg, { acceptance: items });
}

function togglePackageStep(pkg: TaskPackage, index: number): void {
    const items = packageSteps(pkg).map((item, i) =>
        i === index ? { ...item, done: !item.done } : item,
    );
    void patchPackage(pkg, { steps: items });
}

function setPackageStatus(pkg: TaskPackage, status: TaskPackage["status"]): void {
    void patchPackage(pkg, { status });
}

async function removePackage(pkg: TaskPackage): Promise<void> {
    if (packageBusy.value) return;
    if (!window.confirm(`删除任务包「${pkg.module_name}」？`)) return;
    packageBusy.value = true;
    try {
        await deleteTaskPackage(taskId.value, pkg.id);
        packages.value = packages.value.filter((item) => item.id !== pkg.id);
        toast.success("任务包已删除");
    } catch (err) {
        toast.error(err instanceof Error ? err.message : "删除任务包失败");
    } finally {
        packageBusy.value = false;
    }
}

function packageRequirementText(pkg: TaskPackage): string {
    const list = pkg.requirements;
    if (!Array.isArray(list)) return "";
    return list
        .map((item) => (typeof item === "string" ? item : [item.title, item.content].filter(Boolean).join("：")))
        .filter(Boolean)
        .join("\n");
}

function packageDesignText(pkg: TaskPackage): string {
    const list = pkg.design;
    if (!Array.isArray(list)) return "";
    return list
        .map((item) => (typeof item === "string" ? item : [item.title, item.content].filter(Boolean).join("：")))
        .filter(Boolean)
        .join("\n");
}

function packageTone(status: TaskPackage["status"]): string {
    switch (status) {
        case "已通过":
            return "border-emerald-600/30 bg-emerald-50 text-emerald-700";
        case "待复核":
            return "border-amber-500/30 bg-amber-50 text-amber-700";
        case "执行中":
            return "border-sky-500/30 bg-sky-50 text-sky-700";
        default:
            return "border-line bg-paper text-ink-soft";
    }
}

function openComplete(): void {
    if (subtaskPending.value > 0) {
        completeWarnOpen.value = true;
        return;
    }
    openCompleteModal();
}

function openCompleteModal(): void {
    completeWarnOpen.value = false;
    completeForm.value = { summary: "" };
    modal.value = "complete";
}

async function submitComplete(): Promise<void> {
    if (!completeForm.value.summary.trim()) {
        modalError.value = "写一句结果摘要";
        return;
    }
    saving.value = true;
    modalError.value = "";
    try {
        await completeMyTask(taskId.value, completeForm.value.summary.trim());
        modal.value = "";
        toast.success("结果已提交，任务完成");
        await load();
    } catch (err) {
        modalError.value = err instanceof Error ? err.message : "提交失败";
    } finally {
        saving.value = false;
    }
}

/** 项目经理确认复核：通过 / 返工。 */
async function decideReview(decision: "通过" | "返工"): Promise<void> {
    if (reviewSaving.value) return;
    reviewSaving.value = true;
    try {
        await confirmTaskReview(taskId.value, decision, reviewComments.value.trim());
        toast.success(decision === "通过" ? "已确认通过" : "已退回返工");
        reviewComments.value = "";
        await load();
    } catch (err) {
        toast.error(err instanceof Error ? err.message : "操作失败");
    } finally {
        reviewSaving.value = false;
    }
}

async function retryArchive(): Promise<void> {
    if (archiveSaving.value) return;
    archiveSaving.value = true;
    try {
        await retryTaskArchive(taskId.value);
        toast.success("已重新排队归档");
        await load();
    } catch (err) {
        toast.error(err instanceof Error ? err.message : "重试归档失败");
    } finally {
        archiveSaving.value = false;
    }
}

/** 打开产出预览。 */
function openPreview(art: TaskArtifact): void {
    previewArtifact.value = art;
    previewEndpoint.value = artifactPreviewURL(taskId.value, art.id);
    previewOpen.value = true;
}

/** 打开任务模板预览。 */
function openTemplatePreview(): void {
    templatePreviewEndpoint.value = templatePreviewURL(taskId.value);
    templatePreviewOpen.value = true;
}

/** 负责人确认单个产出。 */
async function confirmArtifact(art: TaskArtifact): Promise<void> {
    if (confirming.value) return;
    confirming.value = art.id;
    try {
        await confirmTaskArtifact(taskId.value, art.id);
        toast.success("已确认，正在后台上传文件管理");
        await load();
    } catch (err) {
        toast.error(err instanceof Error ? err.message : "确认产出失败");
    } finally {
        confirming.value = "";
    }
}

/** 通用任务重启。 */
async function doRestartTask(): Promise<void> {
    if (restartBusy.value) return;
    restartBusy.value = true;
    try {
        const res = await restartTask(taskId.value);
        toast.success(`任务已重启，开始第 ${res.attempt} 次执行`);
        await load();
    } catch (err) {
        toast.error(err instanceof Error ? err.message : "重启任务失败");
    } finally {
        restartBusy.value = false;
    }
}

/** 暂不重启。 */
async function dismissRestart(): Promise<void> {
    if (restartBusy.value) return;
    restartBusy.value = true;
    try {
        await dismissTaskRestart(taskId.value);
        toast.success("已标记暂不重启");
        await load();
    } catch (err) {
        toast.error(err instanceof Error ? err.message : "操作失败");
    } finally {
        restartBusy.value = false;
    }
}

async function toggleAgentExecution(): Promise<void> {
    if (executorSaving.value) return;
    executorSaving.value = true;
    const next = agentEnabled.value ? "human" : "agent";
    try {
        await setTaskExecutionMode(taskId.value, next);
        toast.success(next === "agent" ? "已改为自动执行" : "已改为人机协同");
        await load();
    } catch (err) {
        toast.error(err instanceof Error ? err.message : "切换失败");
    } finally {
        executorSaving.value = false;
    }
}

async function openTaskChat(): Promise<void> {
    if (!task.value) return;
    await dock.openTaskChat(task.value.id, task.value.name);
}

async function onSkillInputSubmitted(): Promise<void> {
    skillModalOpen.value = false;
    toast.success("输入已保存，继续执行");
    await load();
}

/** 退回返工提交后刷新任务。 */
async function onReworkSubmitted(): Promise<void> {
    reworkOpen.value = false;
    toast.success("已退回返工，任务将按意见重新执行");
    await load();
}

async function openEdit(): Promise<void> {
    const t = task.value;
    if (!t) return;
    editForm.value = {
        task_type_code: t.task_type_code ?? "",
        contract_instance_id: "",
        source: "中标合同",
        name: t.name,
        description: t.description,
        priority: t.priority,
        skills: t.skills ?? [],
        stage: t.stage,
        owner_id: t.owner_id,
        plan_start: fmtDate(t.plan_start),
        plan_due: fmtDate(t.plan_due),
        estimate_hours: t.estimate_hours ? String(t.estimate_hours) : "",
        execution_mode: t.execution_mode || "agent",
    };
    modal.value = "edit";
    if (!skills.value.length) {
        try {
            skills.value = await listSkills();
        } catch {
            skills.value = [];
        }
    }
    // 阶段下拉与负责人下拉来自项目详情（参与中成员）
    try {
        const detail = await getProject(t.project_id);
        projectStages.value = detail.milestones.map((m) => m.stage);
        projectMembers.value = detail.members
            .filter((m) => m.status === "参与中")
            .map((m) => ({ user_id: m.user_id, name: m.name, project_role: m.project_role }));
    } catch {
        projectStages.value = [];
        projectMembers.value = [];
    }
}

async function submitEdit(): Promise<void> {
    if (!editForm.value.name.trim()) {
        modalError.value = "任务名称不能为空";
        return;
    }
    saving.value = true;
    modalError.value = "";
    try {
        await updateMyTask(taskId.value, {
            name: editForm.value.name.trim(),
            description: editForm.value.description.trim(),
            priority: editForm.value.priority,
            skills: editForm.value.skills,
            stage: editForm.value.stage,
            owner_id: editForm.value.owner_id || undefined,
            plan_start: editForm.value.plan_start || undefined,
            plan_due: editForm.value.plan_due || undefined,
            estimate_hours: editForm.value.estimate_hours === "" ? undefined : Number(editForm.value.estimate_hours),
        });
        modal.value = "";
        toast.success("任务已更新");
        await load();
    } catch (err) {
        modalError.value = err instanceof Error ? err.message : "保存失败";
    } finally {
        saving.value = false;
    }
}

function formatTime(iso: string): string {
    const d = new Date(iso);
    return `${d.getMonth() + 1}/${d.getDate()} ${String(d.getHours()).padStart(2, "0")}:${String(d.getMinutes()).padStart(2, "0")}`;
}

function sizeText(size: number): string {
    return size > 1024 * 1024 ? `${(size / 1024 / 1024).toFixed(1)} MB` : size > 1024 ? `${(size / 1024).toFixed(0)} KB` : `${size} B`;
}

let timer: number | undefined;

onMounted(() => {
    void load();
    // 执行中每 10 秒刷新一次，agent 回写的进展自动出现
    timer = window.setInterval(() => {
if (!document.hidden && !skillModalOpen.value && !reworkOpen.value && task.value?.status === "进行中") void load(true);
    }, 10000);
});

onUnmounted(() => {
    if (timer) window.clearInterval(timer);
    stopAssistPoll();
});
</script>

<template>
    <section class="mx-auto max-w-[1080px]">
        <button class="btn-ghost -ml-2 text-[12px]" type="button" @click="router.back()">← 返回</button>

        <p v-if="error" class="rounded-md mt-4 border border-danger/30 bg-danger-soft/60 px-4 py-3 text-[12.5px] text-danger">
            {{ error }}
        </p>
        <div v-else-if="loading" class="rounded-lg mt-4 border border-line bg-white px-5 py-16 text-center text-[12.5px] text-ink-faint">
            正在加载…
        </div>

        <template v-else-if="task">
            <header class="mt-3 border border-line bg-white px-6 py-5">
                <h2 class="font-display text-[24px] leading-tight tracking-tight text-ink">{{ task.name }}</h2>

                <div class="mt-4 flex flex-wrap gap-2 border-t border-line pt-4">
                    <button
                        v-if="isOwner && task.status !== '进行中' && task.status !== '已废弃'"
                        class="btn-solid !py-1.5 text-[12px]"
                        type="button"
                        @click="startRun"
                    >
                        {{
                            task.status === "已完成"
                                ? "重新打开并开始"
                                : task.status === "已延期"
                                  ? "继续执行"
                                  : "开始任务"
                        }}
                    </button>
                    <button
                        v-if="isOwner && (task.status === '进行中' || task.status === '未开始')"
                        class="btn-quiet !py-1.5 text-[12px]"
                        type="button"
                        @click="delayConfirmOpen = true"
                    >
                        标记延期
                    </button>
                    <button v-if="isOwner && task.status !== '已完成' && task.status !== '已废弃'" class="btn-solid !py-1.5 text-[12px]" type="button" @click="openComplete">
                        任务完成
                    </button>
                    <button
                        v-if="isOwner && (task.restart_requested_at || (task.status === '已完成' && (task.approval_node_name || '').startsWith('02')))"
                        class="btn-quiet !py-1.5 text-[12px]"
                        type="button"
                        :disabled="restartBusy"
                        @click="doRestartTask"
                    >
                        {{ restartBusy ? "重启中…" : "重启任务" }}
                    </button>
                    <button
                        v-if="isOwner && task.restart_requested_at"
                        class="btn-quiet !py-1.5 text-[12px]"
                        type="button"
                        :disabled="restartBusy"
                        @click="dismissRestart"
                    >
                        暂不重启
                    </button>
                    <button
                        v-if="canOperate && (task.archive_status === '待归档' || task.archive_status === '待审批')"
                        class="btn-quiet !py-1.5 text-[12px]"
                        type="button"
                        :disabled="archiveSaving || (task.archive_status === '待审批' && task.approval_status !== '已通过')"
                        :title="task.archive_error || ''"
                        @click="retryArchive"
                    >
                        {{ archiveSaving ? "归档中…" : task.archive_status === "待审批" ? "立即归档" : "重试归档" }}
                    </button>
                    <button v-if="canEdit" class="btn-quiet !py-1.5 text-[12px]" type="button" @click="openEdit">编辑</button>
                    <button v-if="canDelete" class="btn-quiet !py-1.5 text-[12px] !text-danger" type="button" @click="deleteOpen = true">删除任务</button>
                    <a
                        v-if="templateName"
                        class="btn-quiet !py-1.5 text-[12px]"
                        :href="`/api/my/tasks/${task.id}/template`"
                        :title="`下载任务模板：${templateName}`"
                    >
                        下载模板：{{ templateName }}
                    </a>
                    <button
                        v-if="templateName"
                        class="btn-quiet !py-1.5 text-[12px]"
                        type="button"
                        @click="openTemplatePreview"
                    >
                        预览模板
                    </button>
                    <button class="btn-quiet !py-1.5 text-[12px]" type="button" @click="modal = 'timeline'">执行时间线</button>
                    <RouterLink class="btn-ghost !py-1.5 text-[12px]" :to="`/projects/${task.project_id}`">看项目 →</RouterLink>
                </div>
            </header>

    
            <div class="mt-4 grid gap-4 lg:grid-cols-[1.6fr_1fr]">
                <div class="space-y-4">
                    <section class="shell-card px-5 py-4">
                        <h3 class="font-display text-[15px] text-ink">任务描述</h3>
                        <p v-if="task.description" class="mt-2 whitespace-pre-wrap text-[12.5px] leading-6 text-ink-soft">{{ task.description }}</p>
                        <p v-else class="mt-2 text-[12px] text-ink-faint">未填写描述</p>
                    </section>

                    <!-- 智能核对：采购比价通知自动触发，只展示最新一次，不进入产出 -->
                    <section v-if="supportsAssist" class="shell-card px-5 py-4">
                        <div class="flex flex-wrap items-center justify-between gap-2">
                            <div class="flex items-center gap-2">
                                <h3 class="font-display text-[15px] text-ink">智能核对</h3>
                                <span
                                    v-if="assist"
                                    class="rounded-full border px-2 py-0.5 text-[10.5px]"
                                    :class="assistStatusTone"
                                >
                                    {{ assist.status }}
                                </span>
                            </div>
                            <span v-if="assist?.updated_at" class="text-[10.5px] text-ink-faint">
                                {{ fmtTime(assist.updated_at) }} 更新
                            </span>
                        </div>

                        <template v-if="assist">
                            <p class="mt-2 text-[12.5px] leading-6 text-ink-soft">
                                结论：<span class="text-ink">{{ assistConclusion || "—" }}</span>
                            </p>
                            <p
                                v-if="assist.status === '待执行' || assist.status === '执行中'"
                                class="mt-2 rounded-md border border-amber-500/40 bg-amber-50 px-3 py-2 text-[11.5px] text-amber-700"
                            >
                                采购比价结果已收到，平台正在后台生成采购意见与原因描述，通常 1–3 分钟完成，本区块会自动刷新。
                            </p>
                            <div v-if="assist.result_file_name" class="mt-2">
                                <a
                                    class="btn-quiet !py-1 text-[11.5px]"
                                    :href="taskAssistFileURL(task.id, ASSIST_KIND)"
                                    target="_blank"
                                    rel="noopener"
                                >
                                    下载核对结果：{{ assist.result_file_name }}
                                </a>
                            </div>
                            <p
                                v-if="assist.error"
                                class="mt-2 rounded-md border border-danger/30 bg-danger-soft/60 px-3 py-2 text-[11.5px] leading-6 text-danger"
                            >
                                {{ assist.error }}
                            </p>
                            <div v-if="assistHints.length" class="mt-2 rounded-md border border-line bg-paper px-3 py-2">
                                <p class="text-[11px] text-ink-faint">待补资料 / 提示</p>
                                <ul class="mt-1 list-disc space-y-0.5 pl-4 text-[11.5px] leading-5 text-ink-soft">
                                    <li v-for="hint in assistHints" :key="hint">{{ hint }}</li>
                                </ul>
                            </div>
                        </template>
                        <p v-else class="mt-2 text-[12px] leading-6 text-ink-faint">
                            暂无核对结果。采购比价结果推送后，平台会自动获取结果表并在后台核对，不需要负责人上传。
                        </p>
                    </section>

                    <!-- 开发任务包：只对编码、自测试任务显示 -->
                    <section v-if="supportsPackages" class="shell-card px-5 py-4">
                        <div class="flex flex-wrap items-center justify-between gap-2">
                            <div>
                                <h3 class="font-display text-[15px] text-ink">代码仓库</h3>
                                <p class="mt-1 text-[11px] text-ink-faint">编码任务开始前需要先绑定项目代码仓库。</p>
                            </div>
                            <button v-if="canBindRepo" class="btn-quiet !py-1 text-[11.5px]" type="button" :disabled="repoSaving" @click="openRepo">
                                {{ repoUrl ? "修改仓库" : "绑定仓库" }}
                            </button>
                        </div>
                        <div v-if="repoUrl" class="mt-2 rounded-lg border border-line bg-white px-3 py-2 text-[12px]">
                            <p class="break-all font-mono text-[11.5px] text-ink-soft">{{ repoUrl }}</p>
                            <p class="mt-1 text-[10.5px] text-ink-faint">默认分支 {{ repoBranch || "main" }}</p>
                        </div>
                        <p v-else class="mt-2 rounded-md border border-amber-500/40 bg-amber-50 px-3 py-2 text-[11.5px] text-amber-700">
                            未绑定代码仓库。请先绑定仓库地址，否则编码任务不能开始，也不会展示任务包。
                        </p>
                    </section>

                    <section v-if="supportsPackages && task.status !== '已废弃'" class="shell-card px-5 py-4">
                        <div class="flex flex-wrap items-center justify-between gap-2">
                            <div>
                                <h3 class="font-display text-[15px] text-ink">安装与配置 MCP</h3>
                                <p class="mt-1 text-[11px] text-ink-faint">在本地编码前，让本地 Agent 安装并注册 nwbd MCP，用于拉取任务包和回传产出。</p>
                            </div>
                            <button
                                v-if="mcpManifestText"
                                class="btn-quiet !py-1 text-[11.5px]"
                                type="button"
                                @click="copyMcpManifest"
                            >
                                {{ mcpManifestCopied ? "已复制清单" : "复制 MCP 连接清单" }}
                            </button>
                        </div>

                        <ol class="mt-3 list-decimal space-y-2 pl-5 text-[11.5px] leading-6 text-ink-soft">
                            <li>
                                <span class="font-medium text-ink">复制连接清单</span>：把下方清单 JSON 复制给 opencode / Codex 等支持 MCP 的 Agent（也可在「用户信息 → Agent 接入」获取同一份清单）。
                                <p v-if="mcpManifestLoading" class="mt-1 text-[11px] text-ink-faint">正在读取 MCP 连接清单…</p>
                                <p v-else-if="mcpManifestError" class="mt-1 text-[11px] text-danger">
                                    {{ mcpManifestError }}
                                    <button class="ml-1 underline" type="button" @click="loadMcpManifest">重试</button>
                                </p>
                                <pre
                                    v-else-if="mcpManifestText"
                                    class="mt-1 max-h-52 overflow-auto rounded-md border border-line bg-paper px-3 py-2 font-mono text-[10.5px] leading-relaxed text-ink-soft"
                                >{{ mcpManifestText }}</pre>
                                <p v-if="mcpManifestText" class="mt-1 text-[10.5px] text-ink-faint">
                                    清单只包含平台地址、安装包地址与启动命令，不包含访问令牌。
                                </p>
                            </li>
                            <li>
                                <span class="font-medium text-ink">安装并注册 MCP</span>：让 Agent 按自身配置格式安装并注册 <code class="font-mono text-[10.5px]">nwbd</code> MCP（stdio）。
                            </li>
                            <li>
                                <span class="font-medium text-ink">授权登录</span>：Agent 调用 <code class="font-mono text-[10.5px]">auth_start</code>，在浏览器确认授权后再调用 <code class="font-mono text-[10.5px]">auth_status</code> 确认登录。
                            </li>
                            <li>
                                <span class="font-medium text-ink">绑定项目仓库</span>：调用 <code class="font-mono text-[10.5px]">project_repo_bind</code>。
                                <div class="mt-1 rounded-md border border-line bg-paper px-3 py-2 font-mono text-[10.5px] leading-relaxed text-ink-soft">
                                    <div>project_code: {{ projectCode || "（当前项目编号）" }}</div>
                                    <div>repo_url: {{ repoUrl || "（请先在代码仓库中绑定）" }}</div>
                                    <div>default_branch: {{ repoBranch || "main" }}</div>
                                </div>
                                <p v-if="!repoUrl" class="mt-1 text-[10.5px] text-amber-700">
                                    当前任务尚未绑定代码仓库，请先在上方「代码仓库」绑定后再执行编码。
                                </p>
                            </li>
                            <li>
                                <span class="font-medium text-ink">拉取任务包并执行</span>：依次调用
                                <code class="font-mono text-[10.5px]">task_list</code> →
                                <code class="font-mono text-[10.5px]">task_packages</code> →
                                <code class="font-mono text-[10.5px]">task_pull</code>，由宿主 Agent 在本地执行任务（任务 ID：<code class="font-mono text-[10.5px]">{{ task.id }}</code>）。
                            </li>
                            <li>
                                <span class="font-medium text-ink">回传产出</span>：完成后调用 <code class="font-mono text-[10.5px]">task_submit</code> 上传 diff / 变更文件 zip / <code class="font-mono text-[10.5px]">CHANGES.md</code>；MCP 不启动子 Agent，提交后任务转为待复核，不自动完成任务。
                            </li>
                        </ol>
                    </section>

                    <section v-if="supportsPackages && task.status !== '已废弃'" class="shell-card px-5 py-4">
                        <div class="flex flex-wrap items-center justify-between gap-2">
                            <div class="flex items-center gap-2">
                                <h3 class="font-display text-[15px] text-ink">开发任务包</h3>
                                <span v-if="packages.length" class="text-[10.5px] text-ink-faint">
                                    {{ packagePassed }} / {{ packages.length }} 已通过
                                </span>
                            </div>
                            <button
                                v-if="canEditPackages"
                                class="btn-quiet !py-1 text-[11.5px]"
                                type="button"
                                :disabled="packageBusy"
                                @click="generatePackages"
                            >
                                {{ packageBusy ? "处理中…" : "按设计文档拆解" }}
                            </button>
                        </div>

                        <ul v-if="packages.length" class="mt-2 divide-y divide-line">
                            <li v-for="pkg in packages" :key="pkg.id" class="py-1.5">
                                <div class="flex flex-wrap items-center gap-2 text-[12.5px]">
                                    <button
                                        class="shrink-0 text-ink-faint"
                                        type="button"
                                        @click="togglePackageExpanded(pkg.id)"
                                    >
                                        {{ packageExpanded[pkg.id] ? "▾" : "▸" }}
                                    </button>
                                    <span class="min-w-0 flex-1 truncate font-medium text-ink">{{ pkg.module_name }}</span>
                                    <span class="shrink-0 rounded border px-1.5 py-0.5 text-[10px]" :class="packageTone(pkg.status)">
                                        {{ pkg.status }}
                                    </span>
                                    <select
                                        v-if="canEditPackages"
                                        class="field !w-auto !py-0.5 !text-[10.5px]"
                                        :value="pkg.status"
                                        :disabled="packageBusy || (!isOwner && pkg.status === '已通过')"
                                        @change="setPackageStatus(pkg, ($event.target as HTMLSelectElement).value as TaskPackage['status'])"
                                    >
                                        <option value="待执行">待执行</option>
                                        <option value="执行中">执行中</option>
                                        <option value="待复核">待复核</option>
                                        <option value="已通过">已通过</option>
                                    </select>
                                    <a
                                        class="shrink-0 text-[10.5px] text-accent"
                                        :href="taskPackageExportURL(taskId, pkg.id, 'md')"
                                    >导出</a>
                                    <button
                                        v-if="canEditPackages"
                                        class="shrink-0 text-[10.5px] text-ink-faint hover:text-danger"
                                        type="button"
                                        :disabled="packageBusy"
                                        @click="removePackage(pkg)"
                                    >删除</button>
                                </div>

                                <div v-if="packageExpanded[pkg.id]" class="mt-2 space-y-2 rounded-lg border border-line bg-white px-3 py-2 text-[11.5px] leading-6 text-ink-soft">
                                    <p v-if="pkg.module_path">
                                        模块路径：<code class="font-mono text-[11px]">{{ pkg.module_path }}</code>
                                    </p>
                                    <div v-if="pkg.scope?.allow?.length || pkg.scope?.deny?.length">
                                        <p class="text-[10.5px] text-ink-faint">改动范围</p>
                                        <p v-for="v in pkg.scope?.allow ?? []" :key="'a' + v" class="text-emerald-700">允许：<code class="font-mono text-[10.5px]">{{ v }}</code></p>
                                        <p v-for="v in pkg.scope?.deny ?? []" :key="'d' + v" class="text-danger">禁止：<code class="font-mono text-[10.5px]">{{ v }}</code></p>
                                    </div>
                                    <p v-if="packageRequirementText(pkg)" class="whitespace-pre-wrap">
                                        <span class="text-[10.5px] text-ink-faint">需求摘录：</span>{{ packageRequirementText(pkg) }}
                                    </p>
                                    <p v-if="packageDesignText(pkg)" class="whitespace-pre-wrap">
                                        <span class="text-[10.5px] text-ink-faint">设计摘录：</span>{{ packageDesignText(pkg) }}
                                    </p>
                                    <div v-if="pkg.stack?.language || pkg.stack?.build || pkg.stack?.test">
                                        <p class="text-[10.5px] text-ink-faint">技术栈与命令</p>
                                        <p v-if="pkg.stack?.language || pkg.stack?.framework">
                                            {{ [pkg.stack?.language, pkg.stack?.framework].filter(Boolean).join(" / ") }}
                                        </p>
                                        <p v-if="pkg.stack?.build">构建：<code class="font-mono text-[10.5px]">{{ pkg.stack.build }}</code></p>
                                        <p v-if="pkg.stack?.test">测试：<code class="font-mono text-[10.5px]">{{ pkg.stack.test }}</code></p>
                                    </div>
                                    <div v-if="packageSteps(pkg).length">
                                        <p class="text-[10.5px] text-ink-faint">执行步骤</p>
                                        <label v-for="(step, idx) in packageSteps(pkg)" :key="'s' + idx" class="flex items-center gap-2">
                                            <input
                                                class="h-3.5 w-3.5 accent-ink"
                                                type="checkbox"
                                                :checked="!!step.done"
                                                :disabled="!canEditPackages || packageBusy"
                                                @change="togglePackageStep(pkg, idx)"
                                            />
                                            <span :class="step.done ? 'text-ink-faint line-through' : ''">{{ step.text }}</span>
                                        </label>
                                    </div>
                                    <div v-if="packageAcceptance(pkg).length">
                                        <p class="text-[10.5px] text-ink-faint">验收标准（负责人确认）</p>
                                        <label v-for="(item, idx) in packageAcceptance(pkg)" :key="'c' + idx" class="flex items-center gap-2">
                                            <input
                                                class="h-3.5 w-3.5 accent-ink"
                                                type="checkbox"
                                                :checked="!!item.done"
                                                :disabled="!canEditPackages || packageBusy"
                                                @change="togglePackageAcceptance(pkg, idx)"
                                            />
                                            <span :class="item.done ? 'text-ink-faint line-through' : ''">{{ item.text }}</span>
                                        </label>
                                    </div>
                                </div>
                            </li>
                        </ul>
                        <p v-else class="mt-2 text-[12px] text-ink-faint">
                            还没有开发任务包。可以「按设计文档拆解」，也可以手动新增模块。
                        </p>

                        <div v-if="canEditPackages" class="mt-2 flex flex-wrap gap-2 border-t border-line pt-2">
                            <input
                                v-model="newPackageName"
                                class="field min-w-0 flex-1 !py-1 !text-[12px]"
                                placeholder="模块名，例如：用户与权限模块"
                                @keyup.enter="addPackage"
                            />
                            <input
                                v-model="newPackagePath"
                                class="field min-w-0 flex-1 !py-1 !text-[12px]"
                                placeholder="代码路径（可选）"
                                @keyup.enter="addPackage"
                            />
                            <button
                                class="btn-quiet shrink-0 whitespace-nowrap !py-1 text-[11.5px]"
                                type="button"
                                :disabled="packageBusy"
                                @click="addPackage"
                            >
                                新增
                            </button>
                        </div>
                    </section>

                    <!-- 子任务：研发自己拆的执行步骤 -->
                    <section v-if="task.status !== '已废弃'" class="shell-card px-5 py-4">
                        <div class="flex items-center justify-between">
                            <h3 class="font-display text-[15px] text-ink">子任务</h3>
                            <span v-if="subtasks.length" class="text-[10.5px] text-ink-faint">
                                {{ subtaskDone }} / {{ subtasks.length }}
                            </span>
                        </div>
                        <ul v-if="subtasks.length" class="mt-2 divide-y divide-line">
                            <li v-for="s in subtasks" :key="s.id" class="group flex items-center gap-2 py-1.5 text-[12.5px]">
                                <input
                                    class="h-3.5 w-3.5 shrink-0 accent-ink"
                                    type="checkbox"
                                    :checked="s.done"
                                    :disabled="!isOwner || subtaskBusy"
                                    @change="toggleSubtask(s)"
                                />
                                <span class="min-w-0 flex-1" :class="s.done ? 'text-ink-faint line-through' : 'text-ink-soft'">
                                    {{ s.title }}
                                </span>
                                <span v-if="s.done && s.done_by_name" class="shrink-0 text-[10px] text-ink-faint">{{ s.done_by_name }}</span>
                                <button
                                    v-if="isOwner"
                                    class="ml-2 mr-3 shrink-0 whitespace-nowrap text-[10.5px] text-ink-faint opacity-0 transition-opacity hover:text-accent group-hover:opacity-100"
                                    type="button"
                                    @click="askRemoveSubtask(s)"
                                >
                                    删除
                                </button>
                            </li>
                        </ul>
                        <p v-else class="mt-2 text-[12px] text-ink-faint">还没有子任务。可以把自己要做的步骤拆在这里。</p>

                        <div v-if="isOwner" class="mt-2 flex gap-2 border-t border-line pt-2">
                            <input
                                v-model="newSubtask"
                                class="field min-w-0 flex-1 !py-1 !text-[12px]"
                                placeholder="加一条子任务，回车保存"
                                @keyup.enter="addSubtask"
                            />
                            <button
                                class="btn-quiet shrink-0 whitespace-nowrap !py-1 text-[11.5px]"
                                type="button"
                                :disabled="subtaskBusy"
                                @click="addSubtask"
                            >
                                添加
                            </button>
                        </div>
                    </section>

                    <section v-if="task.status !== '已完成' && task.status !== '已废弃'" class="shell-card px-5 py-4">
                        <div class="flex flex-wrap items-center justify-between gap-2">
                            <h3 class="font-display text-[15px] text-ink">执行方式</h3>
                            <span class="rounded border px-2 py-0.5 text-[10.5px]" :class="agentEnabled ? 'border-emerald-600/30 bg-emerald-50 text-emerald-700' : 'border-line bg-paper text-ink-soft'">
                                {{ agentEnabled ? "自动执行" : "人机协同" }}
                            </span>
                        </div>
                        <p class="mt-2 text-[12px] leading-6 text-ink-soft">
                            <template v-if="agentEnabled">
                                执行者会按任务绑定的技能执行。
                                <span v-if="task.agent_state">当前状态：{{ task.agent_state }}。</span>
                                <span v-if="typeSkillNames.length">技能：{{ typeSkillNames.join("、") }}。</span>
                            </template>
                            <template v-else>由负责人本人执行，产出上传到任务产出。</template>
                        </p>
                        <p v-if="task.executor_error" class="mt-1 text-[11.5px] leading-6 text-danger">
                            {{ task.executor_error }}
                        </p>
                        <div class="mt-2 flex flex-wrap gap-2">
                            <button
                                v-if="isOwner || canReview"
                                class="btn-solid !py-1.5 text-[12px]"
                                type="button"
                                :disabled="executorSaving || task.agent_state === '执行中'"
                                @click="toggleAgentExecution"
                            >
                                {{ agentEnabled ? "改为人机协同" : "改为自动执行" }}
                            </button>
                            <button
                                v-if="openSkillRequest"
                                class="btn-solid !py-1.5 text-[12px]"
                                type="button"
                                @click="skillModalOpen = true"
                            >
                                补充输入
                            </button>
                            <button
                                v-if="!agentEnabled"
                                class="btn-solid !py-1.5 text-[12px]"
                                type="button"
                                @click="openTaskChat"
                            >
                                对话
                            </button>
                        </div>
                        <div v-if="inputRequirements.length" class="mt-2 border-t border-line pt-2">
                            <p class="text-[10px] tracking-[0.08em] text-ink-faint uppercase">技能输入</p>
                            <ul class="mt-1 space-y-1.5">
                                <li v-for="item in inputRequirements" :key="item.key" class="text-[12px]">
                                    <div class="flex flex-wrap items-center gap-2">
                                        <span class="rounded border px-1.5 py-0.5 text-[10px]" :class="inputRequirementTone(item.status)">
                                            {{ inputRequirementLabel(item.status) }}
                                        </span>
                                        <span class="text-ink">{{ item.title }}</span>
                                        <span class="text-[10px]" :class="item.required ? 'text-danger' : 'text-ink-faint'">
                                            {{ item.required ? "必填" : "可选" }}
                                        </span>
                                        <span v-if="inputAcceptText(item.accept)" class="text-[10.5px] text-ink-faint">
                                            {{ inputAcceptText(item.accept) }}
                                        </span>
                                    </div>
                                    <div v-if="item.file_name || item.note" class="mt-0.5 text-[11px] leading-5 text-ink-soft">
                                        <span v-if="item.file_name">文件：{{ item.file_name }}</span>
                                        <span v-if="item.from_task_type" class="ml-1 text-ink-faint">（来自 {{ item.from_task_type }}）</span>
                                        <span v-if="item.note" class="ml-1">{{ item.note }}</span>
                                    </div>
                                    <p v-if="item.description" class="mt-0.5 text-[11px] leading-5 text-ink-faint">{{ item.description }}</p>
                                </li>
                            </ul>
                        </div>
                        <p v-else-if="openSkillRequest" class="mt-2 text-[11.5px] leading-6 text-amber-700">
                            {{ openSkillRequest.message }}
                        </p>
                        <div v-if="latestInputFiles.length" class="mt-2 border-t border-line pt-2">
                            <p class="text-[10px] tracking-[0.08em] text-ink-faint uppercase">
                                本轮已上传（第 {{ latestInputRequest?.round }} 轮）
                            </p>
                            <ul class="mt-1 space-y-1">
                                <li v-for="file in latestInputFiles" :key="file.id" class="flex items-center gap-2 text-[12px]">
                                    <a class="min-w-0 flex-1 truncate text-ink hover:underline" :href="skillInputFileURL(taskId, file.id)">
                                        {{ file.name }}
                                    </a>
                                    <span class="text-[10.5px] text-ink-faint">{{ sizeText(file.size) }}</span>
                                </li>
                            </ul>
                            <p v-if="latestInputRequest?.note" class="mt-1 text-[11px] leading-5 text-ink-soft">
                                备注：{{ latestInputRequest.note }}
                            </p>
                        </div>
                    </section>

                    <section v-if="task.review_status || task.executor_feedback || review" class="shell-card px-5 py-4">
                        <div class="flex flex-wrap items-center justify-between gap-2">
                            <h3 class="font-display text-[15px] text-ink">复核</h3>
                            <span class="rounded border px-2 py-0.5 text-[10.5px]" :class="reviewTone">
                                {{ reviewStatusText || "复核" }}
                            </span>
                        </div>
                        <div v-if="reviewBlocks.length" class="mt-2 space-y-1.5">
                            <div v-for="(block, index) in reviewBlocks" :key="index" class="flex gap-2 text-[12px] leading-6 text-ink-soft">
                                <span v-if="block.label" class="w-4 shrink-0 text-right tabular-nums text-ink-faint">{{ block.label }}.</span>
                                <span class="min-w-0 flex-1 whitespace-pre-wrap">{{ block.text }}</span>
                            </div>
                        </div>
                        <p class="mt-1 text-[10.5px] text-ink-faint">
                            <template v-if="review?.reviewer_name">
                                {{ review.reviewer_name }} · 第 {{ review.round }} 轮 · {{ formatTime(review.created_at) }}
                            </template>
                            <template v-else-if="task.review_status === '待复核'">复核者正在检查产出，完成后自动更新。</template>
                            <template v-else>执行完成后的复核记录。</template>
                        </p>
                        <div v-if="task.review_status === '待确认' && canReview" class="mt-3 border-t border-line pt-3">
                            <textarea
                                v-model="reviewComments"
                                class="field h-20 resize-none"
                                placeholder="确认通过可留空；退回返工留空则按 Agent 复核意见"
                            ></textarea>
                            <div class="mt-2 flex gap-2">
                                <button class="btn-solid !py-1.5 text-[12px]" type="button" :disabled="reviewSaving" @click="decideReview('通过')">
                                    确认通过
                                </button>
                                <button class="btn-quiet !py-1.5 text-[12px]" type="button" :disabled="reviewSaving" @click="decideReview('返工')">
                                    退回返工
                                </button>
                            </div>
                        </div>
                        <p v-else-if="task.review_status === '待确认'" class="mt-2 text-[11px] text-ink-faint">等待项目经理确认。</p>
                        <p v-else-if="task.review_status === '待复核'" class="mt-2 text-[11px] text-ink-faint">
                            低风险任务复核通过后直接完成；高风险任务会转项目经理确认。
                        </p>
                    </section>

                    <!-- 阶段产出：补充输入前的中间文件，只供下载 -->
                    <section v-if="stageArtifacts.length" class="shell-card px-5 py-4">
                        <div class="flex flex-wrap items-center justify-between gap-2">
                            <h3 class="font-display text-[15px] text-ink">阶段产出</h3>
                            <span class="text-[10.5px] text-ink-faint">{{ stageArtifacts.length }} 个</span>
                        </div>
                        <p class="mt-2 text-[11.5px] text-ink-faint">中间产物，供下载填写，不参与复核和归档确认。</p>
                        <ul class="mt-2 divide-y divide-line">
                            <li v-for="a in stageArtifacts" :key="a.id" class="py-2 text-[12px]">
                                <div class="flex flex-wrap items-center gap-2">
                                    <span class="min-w-0 flex-1 truncate text-ink">{{ a.name }}</span>
                                    <span class="shrink-0 text-[10.5px] text-ink-faint">{{ sizeText(a.size) }}</span>
                                    <span class="rounded border border-line bg-paper px-1.5 py-0.5 text-[10px] text-ink-soft">阶段产出</span>
                                    <button class="btn-ghost !py-0.5 text-[11px]" type="button" @click="openPreview(a)">预览</button>
                                    <a class="btn-ghost !py-0.5 text-[11px]" :href="artifactURL(task.id, a.id)" target="_blank" rel="noopener">下载</a>
                                </div>
                            </li>
                        </ul>
                    </section>

                    <!-- 待确认产出：复核通过后由负责人逐个确认 -->
                    <section v-if="pendingArtifacts.length && task.status !== '已废弃'" class="shell-card px-5 py-4">
                        <div class="flex flex-wrap items-center justify-between gap-2">
                            <h3 class="font-display text-[15px] text-ink">待确认产出</h3>
                            <span class="text-[10.5px] text-ink-faint">{{ pendingArtifacts.length }} 个</span>
                        </div>
                        <p v-if="task.review_status === '待复核'" class="mt-2 text-[11.5px] text-ink-faint">复核中，复核通过后才能确认。</p>
                        <p v-else-if="task.review_status === '待确认'" class="mt-2 text-[11.5px] text-ink-faint">
                            复核待确认，先在上方处理复核意见；复核通过后才能确认产出。
                        </p>
                        <p v-else-if="approvalLocked" class="mt-2 text-[11.5px] text-ink-faint">04 已进入评审，产出暂不能确认。</p>
                        <ul class="mt-2 divide-y divide-line">
                            <li v-for="a in pendingArtifacts" :key="a.id" class="py-2 text-[12px]">
                                <div class="flex flex-wrap items-center gap-2">
                                    <span class="min-w-0 flex-1 truncate text-ink">{{ a.name }}</span>
                                    <span class="shrink-0 text-[10.5px] text-ink-faint">{{ sizeText(a.size) }}</span>
                                    <span v-if="a.confirm_status && a.confirm_status !== '待确认'" class="rounded border px-1.5 py-0.5 text-[10px]" :class="confirmStatusTone(a)">
                                        {{ confirmStatusText(a) }}
                                    </span>
                                    <button class="btn-ghost !py-0.5 text-[11px]" type="button" @click="openPreview(a)">预览</button>
                                    <a class="btn-ghost !py-0.5 text-[11px]" :href="artifactURL(task.id, a.id)" target="_blank" rel="noopener">下载</a>
                                    <button
                                        v-if="canConfirmArtifacts && (a.confirm_status === '待确认' || a.confirm_status === '失败' || a.confirm_status === '')"
                                        class="btn-solid !px-2 !py-0.5 text-[10.5px]"
                                        type="button"
                                        :disabled="confirming === a.id"
                                        @click="confirmArtifact(a)"
                                    >
                                        {{ confirming === a.id ? "确认中…" : a.confirm_status === "失败" ? "重试" : "确认" }}
                                    </button>
                                    <button
                                        v-if="canConfirmArtifacts && !artifactsUploading"
                                        class="btn-quiet !px-2 !py-0.5 text-[10.5px]"
                                        type="button"
                                        @click="reworkOpen = true"
                                    >
                                        退回返工
                                    </button>
                                </div>
                            </li>
                        </ul>
                        <p v-if="artifactsUploading" class="mt-2 text-[11px] text-ink-faint">产出上传中，上传完成后才能退回返工。</p>
                    </section>


                    <section v-if="task.result && task.status === '已完成'" class="shell-card px-5 py-4">
                        <div class="flex items-center justify-between">
                            <h3 class="font-display text-[15px] text-ink">执行结果</h3>
                            <span class="text-[10.5px] text-ink-faint">
                                {{ task.result.agent }}<template v-if="task.result.finished_at"> · {{ fmtDate(task.result.finished_at) }}</template>
                            </span>
                        </div>
                        <pre class="mt-2 whitespace-pre-wrap bg-paper px-3 py-2 text-[12px] leading-6 text-ink-soft">{{ task.result.summary || "（无摘要）" }}</pre>
                        <div v-if="task.result.artifacts.length" class="mt-2 flex flex-wrap gap-1.5">
                            <span v-for="a in task.result.artifacts" :key="a" class="rounded border border-line bg-white px-1.5 py-0.5 font-mono text-[10.5px] text-ink-soft">
                                {{ a }}
                            </span>
                        </div>
                    </section>
                </div>

                <div class="space-y-4">
                    <section class="shell-card px-5 py-4">
                        <h3 class="font-display text-[15px] text-ink">任务信息</h3>
                        <dl class="mt-2 divide-y divide-line text-[12px]">
                            <div class="flex justify-between py-1.5">
                                <dt class="text-ink-faint">状态</dt>
                                <dd>
                                    <span class="rounded border px-2 py-0.5 text-[10.5px]" :class="taskTone(task.status)" :title="task.void_reason || ''">{{ task.status }}</span>
                                    <p v-if="task.status === '已废弃' && task.void_reason" class="mt-1 text-[11px] leading-relaxed text-ink-faint">
                                        {{ task.void_reason }}
                                    </p>
                                    <span v-if="task.overdue" class="ml-1 text-[10.5px] text-danger">已逾期</span>
                                </dd>
                            </div>
                            <div class="flex justify-between py-1.5">
                                <dt class="text-ink-faint">优先级</dt>
                                <dd class="text-ink">{{ task.priority }}</dd>
                            </div>
                            <div v-if="task.task_type === '项目策划'" class="flex justify-between py-1.5">
                                <dt class="text-ink-faint">任务类型</dt>
                                <dd class="text-ink">{{ task.approval_instance_id ? "项目策划（钉钉审批）" : "项目策划" }}</dd>
                            </div>
                            <div class="flex justify-between py-1.5">
                                <dt class="text-ink-faint">执行次数</dt>
                                <dd class="text-ink">{{ task.attempt_count > 0 ? `第 ${task.attempt_count} 次` : "—" }}</dd>
                            </div>
                            <div class="flex justify-between py-1.5">
                                <dt class="text-ink-faint">所属项目</dt>
                                <dd class="max-w-[180px] truncate text-ink">{{ task.project_name }}</dd>
                            </div>
                            <div class="flex justify-between py-1.5">
                                <dt class="text-ink-faint">阶段</dt>
                                <dd class="text-ink">{{ task.stage || "—" }}</dd>
                            </div>
                            <div class="flex justify-between py-1.5">
                                <dt class="text-ink-faint">负责人</dt>
                                <dd class="text-ink">{{ task.owner_name }}</dd>
                            </div>
                            <div class="flex justify-between py-1.5">
                                <dt class="text-ink-faint">下发人</dt>
                                <dd class="text-ink">{{ task.creator_name || "—" }}</dd>
                            </div>
                            <div class="flex justify-between py-1.5">
                                <dt class="text-ink-faint">计划</dt>
                                <dd class="text-ink">{{ fmtDate(task.plan_start) || "—" }} ~ {{ fmtDate(task.plan_due) || "—" }}</dd>
                            </div>
                            <div class="flex justify-between py-1.5">
                                <dt class="text-ink-faint">预估工时</dt>
                                <dd class="text-ink">{{ task.estimate_hours }} h</dd>
                            </div>
                            <div class="flex justify-between py-1.5">
                                <dt class="text-ink-faint">已记工时</dt>
                                <dd class="text-ink">{{ task.actual_hours }} h</dd>
                            </div>
                            <div class="flex justify-between py-1.5">
                                <dt class="text-ink-faint">工时差额</dt>
                                <dd class="text-ink">
                                    {{ Math.max(task.estimate_hours - task.actual_hours, 0).toFixed(2) }} h
                                    <button class="ml-2 text-[11px] text-accent" type="button" @click="timesheetDetailOpen = true">明细</button>
                                </dd>
                            </div>
                            <div v-if="task.status === '进行中'" class="flex justify-between py-1.5">
                                <dt class="text-ink-faint">最后活动</dt>
                                <dd class="text-ink">{{ relativeTime(task.last_event_at || task.updated_at) }}</dd>
                            </div>
                            <div class="flex justify-between py-1.5">
                                <dt class="text-ink-faint">更新于</dt>
                                <dd class="text-ink-soft">{{ formatTime(task.updated_at) }}</dd>
                            </div>
                        </dl>
                    </section>

                    <section v-if="task.approval_instance_id" class="shell-card px-5 py-4">
                        <div class="flex flex-wrap items-center justify-between gap-2">
                            <h3 class="font-display text-[15px] text-ink">
                                {{ task.task_type === "项目策划" ? "钉钉审批" : "采购审批" }}
                            </h3>
                            <span
                                class="rounded border px-2 py-0.5 text-[10.5px]"
                                :class=" 
                                    approval?.status === '已通过'
                                        ? 'border-emerald-600/30 bg-emerald-50 text-emerald-700'
                                        : approval?.status === '已拒绝'
                                          ? 'border-danger/40 bg-danger-soft text-danger'
                                          : approval?.status === '已撤销'
                                            ? 'border-line bg-paper text-ink-faint'
                                            : 'border-amber-500/40 bg-amber-50 text-amber-700'
                                "
                            >
                                {{ approval?.status || task.approval_status || "审批中" }}
                            </span>
                        </div>
                        <p v-if="!task.approval_instance_id" class="mt-2 text-[12px] text-ink-faint">未关联审批实例</p>
                        <template v-else>
                            <dl class="mt-2 divide-y divide-line text-[12px]">
                                <div class="flex justify-between py-1.5">
                                    <dt class="text-ink-faint">审批编号</dt>
                                    <dd class="font-mono text-[11px] text-ink-soft">{{ approval?.business_id || "—" }}</dd>
                                </div>
                                <div class="flex justify-between py-1.5">
                                    <dt class="text-ink-faint">发起时间</dt>
                                    <dd class="text-ink-soft">{{ approval?.create_time ? formatTime(approval.create_time) : "—" }}</dd>
                                </div>
                            </dl>
                            <div v-if="approval?.operations?.length" class="mt-2 space-y-1.5 border-t border-line pt-2">
                                <p
                                    v-for="(op, idx) in approval.operations.slice(-6)"
                                    :key="idx"
                                    class="text-[11px] leading-relaxed text-ink-soft"
                                >
                                    <span class="text-ink-faint">{{ formatTime(op.date) }}</span>
                                    <span class="ml-1.5">{{ op.show_name || op.type }}</span>
                                    <span v-if="op.result" class="ml-1">· {{ op.result === "AGREE" ? "同意" : op.result === "REFUSE" ? "拒绝" : op.result }}</span>
                                    <span v-if="op.remark" class="ml-1 text-ink-faint">「{{ op.remark }}」</span>
                                </p>
                            </div>
                        </template>
                    </section>

                    <section class="shell-card px-5 py-4">
                        <h3 class="font-display text-[15px] text-ink">执行配置</h3>

                        <p class="mt-3 text-[10.5px] font-medium tracking-[0.08em] text-ink-faint uppercase">推荐环境</p>
                        <dl class="mt-1 divide-y divide-line text-[12px]">
                            <div class="flex items-center justify-between py-1.5">
                                <dt class="text-ink-faint">平台</dt>
                                <dd>
                                    <span
                                        v-if="task.recommended_platform"
                                        class="rounded border border-line bg-paper px-1.5 py-0.5 font-mono text-[10.5px] text-ink-soft"
                                    >{{ task.recommended_platform }}</span>
                                    <span v-else class="text-[11px] text-ink-faint">不限制</span>
                                </dd>
                            </div>
                            <div class="flex items-center justify-between py-1.5">
                                <dt class="text-ink-faint">模型</dt>
                                <dd class="max-w-[180px] text-right">
                                    <span
                                        v-if="task.recommended_model"
                                        class="rounded inline-block max-w-full truncate border border-line bg-paper px-1.5 py-0.5 font-mono text-[10.5px] text-ink-soft"
                                        :title="task.recommended_model"
                                    >{{ task.recommended_model }}</span>
                                    <span v-else class="text-[11px] text-ink-faint">不限制</span>
                                </dd>
                            </div>
                        </dl>

                        <div class="my-3 border-t border-line"></div>

                        <div class="flex items-center justify-between">
                            <p class="text-[10.5px] font-medium tracking-[0.08em] text-ink-faint uppercase">绑定技能</p>
                            <span v-if="task.skills?.length" class="text-[10.5px] text-ink-faint">{{ task.skills.length }} 个</span>
                        </div>
                        <ul v-if="task.skills?.length" class="mt-1 divide-y divide-line">
                            <li v-for="s in task.skills" :key="s.name" class="flex items-center gap-2 py-1.5">
                                <span class="min-w-0 truncate font-mono text-[12px] text-ink" :title="s.name">{{ s.name }}</span>
                                <a
                                    v-if="skillsBase"
                                    :href="skillUrl(s.name)"
                                    target="_blank"
                                    rel="noopener"
                                    class="shrink-0 text-ink-faint transition hover:text-accent"
                                    :title="`在技能库查看 ${s.name}`"
                                    aria-label="在技能库查看"
                                >
                                    <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" class="h-3.5 w-3.5">
                                        <path d="M14 4h6v6" />
                                        <path d="M20 4 10 14" />
                                        <path d="M20 14v5a1 1 0 0 1-1 1H5a1 1 0 0 1-1-1V5a1 1 0 0 1 1-1h5" />
                                    </svg>
                                </a>
                                <span
                                    v-if="s.source"
                                    class="rounded ml-auto shrink-0 border border-line bg-paper px-1 py-0.5 text-[9.5px] text-ink-faint"
                                >{{ s.source === "type" ? "类型固定" : "自加" }}</span>
                            </li>
                        </ul>
                        <p v-else class="mt-2 text-[12px] text-ink-faint">未绑定技能。任务可以人机协同，也可以在「编辑」里绑定技能。</p>
                    </section>

                    <!-- 产出（放右侧） -->
                    <section class="shell-card px-5 py-4">
                        <div class="flex flex-wrap items-center justify-between gap-2">
                            <h3 class="font-display text-[15px] text-ink">产出</h3>
                            <button v-if="canOperate && task.status !== '已废弃'" class="btn-quiet !py-1 text-[11.5px]" type="button" :disabled="uploading" @click="pickArtifact">
                                {{ uploading ? "上传中…" : task.task_type === "项目策划" ? "+ 上传策划书" : "+ 上传产出" }}
                            </button>
                        </div>
                        <input
                            id="artifact-file"
                            type="file"
                            class="hidden"
                            :accept="task.task_type === '项目策划' ? '.docx' : undefined"
                            @change="onUploadArtifact"
                        />
                        <ul v-if="confirmedArtifacts.length" class="mt-2 divide-y divide-line">
                            <li v-for="a in confirmedArtifacts" :key="a.id" class="py-2 text-[12px]">
                                <div class="flex items-center gap-3">
                                    <span class="min-w-0 flex-1 truncate text-ink">{{ a.name }}</span>
                                    <span class="shrink-0 text-[10.5px] text-ink-faint">{{ sizeText(a.size) }}</span>
                                    <button class="btn-ghost !py-0.5 text-[11px]" type="button" @click="openPreview(a)">预览</button>
                                    <a class="btn-ghost !py-0.5 text-[11px]" :href="artifactURL(task.id, a.id)" target="_blank" rel="noopener">下载</a>
                                </div>
                                <div class="mt-0.5 flex flex-wrap items-center gap-x-2 text-[10.5px] text-ink-faint">
                                    <span>{{ a.storage === "platform" ? "平台存储" : `归档到：${a.folder || "未归档"}` }}</span>
                                    <span v-if="a.uploader_name">· {{ a.uploader_name }}</span>
                                    <span>· {{ a.attempt > 0 ? `第 ${a.attempt} 次执行` : "任务建立" }}</span>
                                    <span>· {{ fmtTime(a.created_at) }}</span>
                                </div>
                            </li>
                        </ul>
                        <p v-else class="mt-2 text-[12px] text-ink-faint">还没有已确认的产出。</p>
                    </section>

                </div>
            </div>
        </template>

        <Modal :open="modal === 'timeline'" title="执行时间线" width="680px" @close="modal = ''">
            <div class="flex items-center justify-between">
                <p class="text-[10.5px] text-ink-faint">按下发与执行轮次分组</p>
                <span class="text-[10.5px] text-ink-faint">{{ events.length }} 条</span>
            </div>

            <div v-if="events.length" class="mt-3 max-h-[420px] space-y-4 overflow-y-auto pr-1">
                <div v-for="g in eventGroups" :key="g.attempt" class="border-l border-line pl-4">
                    <p class="mb-2 text-[10.5px] font-medium tracking-[0.08em] text-ink-faint uppercase">
                        {{ g.attempt > 0 ? `第 ${g.attempt} 次执行` : "任务建立" }}
                    </p>
                    <ul class="space-y-3">
                        <li v-for="e in g.items" :key="e.id" class="relative">
                            <span class="absolute -left-[21px] top-1.5 h-2 w-2 rounded-full bg-ink/40"></span>
                            <p class="whitespace-pre-wrap text-[12.5px] leading-6 text-ink-soft">{{ e.message }}</p>
                            <p class="mt-0.5 text-[10.5px] text-ink-faint">
                                {{ formatTime(e.at) }}<template v-if="e.actor"> · {{ e.actor }}</template>
                            </p>
                        </li>
                    </ul>
                </div>
            </div>
            <p v-else class="mt-3 text-[12px] text-ink-faint">还没有记录</p>

            <template #footer>
                <button class="btn-quiet" type="button" @click="modal = ''">关闭</button>
            </template>
        </Modal>

        <Modal :open="modal === 'complete'" title="完成并提交结果" width="560px" @close="modal = ''">
            <label class="flex flex-col gap-1">
                <span class="label !mb-0">结果摘要 <b class="text-danger">*</b></span>
                <textarea v-model="completeForm.summary" class="field h-32 resize-none" placeholder="做了什么、结果如何"></textarea>
            </label>
            <p class="mt-2 text-[10.5px] leading-relaxed text-ink-faint">
                执行结果只归档<strong class="text-ink-soft">本次执行</strong>的产出，历史产出不并入。
            </p>
            <p v-if="task?.task_type === '项目策划' && !reusablePlanArtifact" class="mt-1 text-[10.5px] leading-relaxed text-ink-faint">
                项目策划任务：产出就是项目策划书（.docx）。完成后会按策划书里的进度计划与经费计划填充项目阶段计划与预算，没上传策划书不能完成。
            </p>
            <p v-if="reusablePlanArtifact" class="mt-1 rounded-md border border-amber-200 bg-amber-50 px-3 py-2 text-[10.5px] leading-relaxed text-amber-800">
                本次执行没有新的策划书产出，将沿用第 {{ reusablePlanArtifact.attempt }} 次执行的产出完成任务：<span class="font-mono">{{ reusablePlanArtifact.name }}</span>
            </p>
            <div v-if="currentArtifacts.length" class="rounded-lg mt-2 border border-line bg-white px-3 py-2">
                <p class="text-[10.5px] text-ink-faint">本次执行的产出（{{ currentArtifacts.length }}）</p>
                <ul class="mt-1 space-y-0.5">
                    <li v-for="a in currentArtifacts" :key="a.id" class="truncate font-mono text-[11px] text-ink-soft">{{ a.name }}</li>
                </ul>
            </div>
            <p v-else class="mt-2 text-[11px] text-ink-faint">{{ reusablePlanArtifact ? "本次执行未上传新产出（将沿用历史策划书）。" : "本次执行还没有上传产出。" }}</p>
            <p v-if="modalError" class="rounded-md mt-3 border border-danger/30 bg-danger-soft/60 px-3 py-2 text-[12px] text-danger">{{ modalError }}</p>
            <template #footer>
                <button class="btn-quiet" type="button" @click="modal = ''">取消</button>
                <button class="btn-solid" type="button" :disabled="saving" @click="submitComplete">{{ saving ? "提交中…" : "提交并完成" }}</button>
            </template>
        </Modal>

        <Modal :open="modal === 'repo'" title="代码仓库" width="620px" @close="modal = ''">
            <p class="text-[11px] leading-relaxed text-ink-faint">
                平台登记的仓库地址是事实来源，本地 Agent 会按这个地址自动 clone 到本机工作区。
                只保存地址，不要填写 Git 密码或 token。
            </p>
            <div class="mt-3 grid gap-3">
                <label class="flex flex-col gap-1">
                    <span class="label !mb-0">仓库地址</span>
                    <input v-model="repoForm.repo_url" class="field font-mono !text-[12px]" placeholder="git@git.nwbd.net:course/exam.git" />
                </label>
                <label class="flex flex-col gap-1">
                    <span class="label !mb-0">默认分支</span>
                    <input v-model="repoForm.default_branch" class="field font-mono !text-[12px]" placeholder="main" />
                </label>
            </div>
            <p v-if="modalError" class="rounded-md mt-3 border border-danger/30 bg-danger-soft/60 px-3 py-2 text-[12px] text-danger">{{ modalError }}</p>
            <template #footer>
                <button class="btn-quiet" type="button" @click="modal = ''">取消</button>
                <button class="btn-solid" type="button" :disabled="repoSaving" @click="saveRepo">{{ repoSaving ? "保存中..." : "保存" }}</button>
            </template>
        </Modal>

        <Modal :open="modal === 'edit'" title="编辑任务" width="640px" @close="modal = ''">
            <TaskFormFields
                :model="editForm"
                :stages="projectStages"
                :members="projectMembers"
                :skills="skills"
                :locked-skills="typeSkillNames"
            />
            <p class="mt-2 text-[10.5px] leading-relaxed text-ink-faint">
                改「负责人」即转派：新负责人接手开始/工时/产出，原负责人随之失去该任务的操作入口。
            </p>

            <p v-if="modalError" class="rounded-md mt-3 border border-danger/30 bg-danger-soft/60 px-3 py-2 text-[12px] text-danger">{{ modalError }}</p>
            <template #footer>
                <button class="btn-quiet" type="button" @click="modal = ''">取消</button>
                <button class="btn-solid" type="button" :disabled="saving" @click="submitEdit">{{ saving ? "保存中…" : "保存" }}</button>
            </template>
        </Modal>

        <ConfirmDialog
            :open="completeWarnOpen"
            title="提示"
            :message="`还有 ${subtaskPending} 项子任务未完成，仍要完成吗？`"
            confirm-text="仍要完成"
            tone="warn"
            @confirm="openCompleteModal"
            @cancel="completeWarnOpen = false"
        />

        <ConfirmDialog
            :open="delayConfirmOpen"
            title="标记延期"
            message="标记延期后任务会暂停，随时可以点「继续执行」恢复；不会结束任务，也不影响已记录的内容。"
            confirm-text="标记延期"
            tone="warn"
            @confirm="delayConfirmOpen = false; changeStatus('已延期')"
            @cancel="delayConfirmOpen = false"
        />

        <ConfirmDialog
            :open="subtaskDeleteOpen"
            title="删除子任务"
            :message="`确定删除「${subtaskDeleteTarget?.title || ''}」吗？删除后不可恢复。`"
            confirm-text="删除"
            tone="danger"
            @confirm="removeSubtask"
            @cancel="subtaskDeleteOpen = false"
        />

        <ConfirmDialog
            :open="deleteOpen"
            title="删除任务"
            :message="`确认删除任务「${task?.name || ''}」？删除后不可恢复，相关子任务、产出、任务包、时间线和工时记录会一并删除。`"
            confirm-text="删除"
            tone="danger"
            @confirm="deleteTask"
            @cancel="deleteOpen = false"
        />

        <SkillInputModal
            v-if="skillModalOpen && openSkillRequest"
            :task-id="taskId"
            :request="openSkillRequest"
            @close="skillModalOpen = false"
            @submitted="onSkillInputSubmitted"
        />
        <SkillInputModal
            v-if="reworkOpen"
            :task-id="taskId"
            :request="null"
            mode="rework"
            @close="reworkOpen = false"
            @submitted="onReworkSubmitted"
        />

        <FilePreview
            :open="previewOpen"
            :name="previewArtifact?.name || ''"
            :size="previewArtifact?.size"
            :task-id="taskId"
            :artifact-id="previewArtifact?.id"
            :preview-endpoint="previewEndpoint"
            @close="previewOpen = false"
        />
        <FilePreview
            :open="templatePreviewOpen"
            :name="templateName"
            :preview-endpoint="templatePreviewEndpoint"
            @close="templatePreviewOpen = false"
        />

        <Modal :open="timesheetDetailOpen" title="工时明细" width="520px" @close="timesheetDetailOpen = false">
            <div v-if="bookedRows.length" class="space-y-1">
                <div v-for="row in bookedRows" :key="row.date" class="flex items-center justify-between text-[12px]">
                    <span class="text-ink-soft">{{ row.date }}</span>
                    <span class="text-ink">{{ row.hours }} h</span>
                </div>
                <div class="mt-2 flex items-center justify-between border-t border-line pt-2 text-[12px]">
                    <span class="text-ink-faint">合计</span>
                    <b class="text-ink">{{ bookedTotal }} h</b>
                </div>
            </div>
            <p v-else class="text-[12px] text-ink-faint">还没有工时记录。</p>
            <template #footer>
                <button class="btn-quiet" type="button" @click="timesheetDetailOpen = false">关闭</button>
            </template>
        </Modal>
    </section>
</template>

