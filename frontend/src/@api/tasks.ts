/** 我的任务（看板）接口。 */

import { query, request } from "@/@api/http";

export type TaskStatus = "未开始" | "进行中" | "已完成" | "已延期" | "已废弃";

export interface TaskResult {
    summary: string;
    artifacts: string[];
    agent: string;
    finished_at: string | null;
}

export interface TaskSkill {
    name: string;
    version: number | null;
    /** type = 任务类型带的（锁定，不可删）；manual = 任务里自己加的 */
    source?: "type" | "manual";
}

export interface BoardTask {
    id: string;
    project_id: string;
    project_name: string;
    stage: string;
    name: string;
    description: string;
    priority: "P0" | "P1" | "P2";
    tags: string[];
    links: { label: string; url: string }[];
    owner_id: string;
    owner_name: string;
    job_type: string;
    plan_start: string | null;
    plan_due: string | null;
    actual_done: string | null;
    status: TaskStatus;
    /** 废弃原因（状态为「已废弃」时展示） */
    void_reason: string;
    estimate_hours: number;
    actual_hours: number;
    overdue: boolean;
    result: TaskResult | null;
    skill: { name: string; version: number | null } | null;
    skills: TaskSkill[];
    attempt_count: number;
    last_event_at: string | null;
    updated_at: string;
    created_at: string;
    created_by: string;
    creator_name: string;
    task_type: string;
    task_type_code: string;
    /** 产出归档到文件管理的哪个一级目录（任务创建时的快照）。 */
    archive_folder: string;
    /** 下发时从任务类型快照的推荐执行环境（空 = 不限制）。 */
    recommended_platform: string;
    recommended_model: string;
    /** 子任务进度（0/0 表示没有子任务）。 */
    subtask_total: number;
    subtask_done: number;
    approval_instance_id: string;
    approval_status: string;
    approval_node_name: string;
    restart_requested_at: string | null;
    /** 复核状态：'' / 待复核 / 待确认 / 通过 / 返工。 */
    review_status: string;
    review_rounds: number;
    reviewer_actor_id: string;
    /** 上一轮复核反馈，返工时写给执行者。 */
    executor_feedback: string;
    /** 归档状态：'' / 待审批 / 待归档 / 已归档 / 平台存储。 */
    archive_status: string;
    archive_error: string;
    /** 平台执行状态：'' / 待执行 / 执行中 / 待补充。 */
    agent_state: string;
    input_request_id: string;
    executor_actor_id: string;
    executor_error: string;
    /** 执行方式：agent / human。 */
    execution_mode: string;
    /** 技能输入清单：平台已提供 / 上游带入 / 待上传。 */
    input_requirements?: TaskInputRequirement[];
}

/** 技能输入清单的一项。 */
export interface TaskInputRequirement {
    key: string;
    title: string;
    description?: string;
    required: boolean;
    accept?: string[];
    source: "platform" | "upstream" | "upload" | "optional" | string;
    /** provided = 已提供，pending = 待上传，optional = 可选，waiting = 等待上游，skipped = 上游任务已跳过。 */
    status: "provided" | "pending" | "optional" | "waiting" | "skipped" | string;
    file_name?: string;
    from_task?: string;
    from_task_type?: string;
    skipped_task_types?: string[];
    note?: string;
}

export interface TaskStats {
    total: number;
    by_status: Record<string, number>;
    overdue: number;
}

export interface TaskEvent {
    id: string;
    type: string;
    message: string;
    actor: string;
    level: string;
    attempt: number;
    at: string;
}

/** 任务内部的 TODO（研发拆解的细项）。 */
export interface Subtask {
    id: string;
    task_id: string;
    title: string;
    done: boolean;
    sort_order: number;
    created_by: string;
    creator_name: string;
    created_at: string;
    done_by: string;
    done_by_name: string;
    done_at: string | null;
}

export interface TaskReview {
    id: string;
    verdict: string;
    comments: string;
    evidence: Record<string, unknown>;
    reviewer_name: string;
    round: number;
    created_at: string;
}

export interface TaskDetail {
    task: BoardTask;
    events: TaskEvent[];
    artifacts: TaskArtifact[];
    subtasks: Subtask[];
    review: TaskReview | null;
    can_edit: boolean;
    /** 是否可删除人工下发的任务（项目经理 / 部门经理）。 */
    can_delete: boolean;
    can_operate: boolean;
    can_review: boolean;
    is_owner: boolean;
    /** ??????????????????????? */
    repo_url?: string;
    default_branch?: string;
    project_code?: string;
    creator_name: string;
    /** 任务类型配置的模板文件名；空表示没有模板。 */
    template_name?: string;
    template_path?: string;
    /** 线上技能库地址，用于技能跳转。 */
    skills_base: string;
}

export interface TaskArtifact {
    id: string;
    name: string;
    /** 归档到文件管理的目录。 */
    folder: string;
    /** filemanage = 文件管理，platform = 平台存储。 */
    storage?: string;
    size: number;
    content_type: string;
    uploaded_by: string;
    uploader_name: string;
    /** 上传时任务处于第几次执行；0 表示任务建立时上传。 */
    attempt: number;
    /** 产出确认状态：待确认 / 待上传 / 上传中 / 已确认 / 失败。 */
    confirm_status?: string;
    archive_name?: string;
    confirm_error?: string;
    confirmed_by?: string;
    confirmed_at?: string | null;
    created_at: string;
}

/** 任务类型字典项（来自《任务类型归档阶段对照表》）。 */
export interface TaskTypeOption {
    code: string;
    name: string;
    group_name: string;
    archive_stage: string;
    archive_folder: string;
    /** project = 落项目目录；public = 落公共空间「研发部」 */
    archive_target: "project" | "public";
    archive_note: string;
    description: string;
    recommended_platform: string;
    recommended_model: string;
    /** 这类任务默认由哪个项目岗位负责（空 = 未配置）。 */
    default_project_role: string;
    /** 任务模板在 Nextcloud 里的相对路径（空 = 没有模板）。 */
    template_path: string;
    /** 前置任务类型编码：全部完成后才下发。 */
    depends_on: string[];
    sort_order: number;
    enabled: boolean;
    updated_at: string;
    skills: { name: string; version: number | null }[];
}

/** 任务类型下拉数据；all=true 仅供管理页（含停用）。 */
export async function listTaskTypes(all = false): Promise<TaskTypeOption[]> {
    const data = await request<{ items: TaskTypeOption[]; total: number }>(
        `/api/task-types${all ? "?all=1" : ""}`,
    );
    return data.items;
}

export interface TaskTypePayload {
    name: string;
    group_name: string;
    description: string;
    archive_stage: string;
    archive_folder: string;
    archive_target: "project" | "public";
    archive_note: string;
    /** 推荐平台，如 opencode / codex / claude-code / cursor（空 = 不限制）。 */
    recommended_platform: string;
    /** 推荐模型，如 deepseek / gpt / claude（空 = 不限制）。 */
    recommended_model: string;
    /** 默认项目岗位（空 = 未配置）。 */
    default_project_role: string;
    /** 任务模板在 Nextcloud 里的相对路径（空 = 没有模板）。 */
    template_path: string;
    /** 前置任务类型编码。 */
    depends_on: string[];
    sort_order: number;
    skills: { name: string; version: number | null }[];
    /** 前置依赖变化时必须为 true（前端二次确认后才带）。 */
    confirm?: boolean;
    /** 影响清单指纹，防止“看清单到点确认之间任务又变化”。 */
    preview_fingerprint?: string;
}

/** 新建任务类型（管理页）。 */
export function createTaskType(payload: TaskTypePayload): Promise<TaskTypeOption> {
    return request<TaskTypeOption>("/api/task-types", { method: "POST", body: JSON.stringify(payload) });
}

/** 编辑任务类型（编码不可改）。 */
export function updateTaskType(code: string, payload: TaskTypePayload): Promise<TaskTypeOption> {
    return request<TaskTypeOption>(`/api/task-types/${code}`, {
        method: "PATCH",
        body: JSON.stringify(payload),
    });
}

/** 启用 / 停用任务类型。 */
/** 前置依赖变更影响清单里的一条任务。 */
export interface DependencyImpactTask {
    task_id: string;
    project_id: string;
    project_name: string;
    name: string;
    stage: string;
    status: TaskStatus;
    owner_name: string;
    attempt: number;
    has_output: boolean;
    /** 有未结束的执行，确认后会先中止再废弃。 */
    running: boolean;
}

/** 前置依赖变更影响清单。 */
export interface DependencyImpact {
    /** 将被停止并废弃（有在途执行）。 */
    stop_and_void: DependencyImpactTask[];
    /** 将被直接废弃。 */
    void: DependencyImpactTask[];
    /** 新依赖在该项目已满足，不受影响。 */
    untouched: DependencyImpactTask[];
    /** 清单指纹，提交时带回做乐观校验。 */
    fingerprint: string;
}

/** 预检：计算修改前置依赖后的影响清单（只读，不落任何变更）。 */
export function previewTaskTypeDependency(code: string, dependsOn: string[]): Promise<DependencyImpact> {
    return request<DependencyImpact>(`/api/task-types/${code}/dependency-preview`, {
        method: "POST",
        body: JSON.stringify({ depends_on: dependsOn }),
    });
}

export function setTaskTypeStatus(code: string, enabled: boolean): Promise<{ ok: boolean }> {
    return request<{ ok: boolean }>(`/api/task-types/${code}/status`, {
        method: "PATCH",
        body: JSON.stringify({ enabled }),
    });
}

/** 删除任务类型（有任务引用时后端会拒绝）。 */
export function deleteTaskType(code: string): Promise<{ ok: boolean }> {
    return request<{ ok: boolean }>(`/api/task-types/${code}`, { method: "DELETE" });
}


export interface SkillItem {
    name: string;
    display_name: string;
    summary: string;
    current_version: number;
    version_count: number;
}

export interface SkillDetail {
    name: string;
    display_name: string;
    summary: string;
    current_version: number;
    versions: { version: number; status: string; changelog: string }[];
}

export interface TimesheetSuggestion {
    date: string;
    suggested: number;
    already: number;
    default: number;
}

export interface TimesheetInfo {
    task_id: string;
    estimate: number;
    actual: number;
    plan_start: string | null;
    plan_due: string | null;
    rate: number;
    booked: Record<string, number>;
    suggestions: TimesheetSuggestion[];
    reason: string;
}

/** 任务列表 + 统计。 */
export async function listMyTasks(filters: { status?: string; keyword?: string; scope?: string } = {}): Promise<{
    items: BoardTask[];
    stats: TaskStats;
}> {
    return request<{ items: BoardTask[]; stats: TaskStats }>(`/api/my/tasks${query(filters)}`);
}

/** 任务详情（含时间线）。 */
export function getMyTask(id: string): Promise<TaskDetail> {
    return request<TaskDetail>(`/api/my/tasks/${id}`);
}

/** 删除人工下发的任务（仅项目经理 / 部门经理）。 */
export function deleteMyTask(id: string): Promise<{ ok: boolean }> {
    return request<{ ok: boolean }>(`/api/my/tasks/${id}`, { method: "DELETE" });
}

/** 任务辅助任务（智能核对）最新一条。 */
export interface TaskAssist {
    id: string;
    kind: string;
    status: "待执行" | "执行中" | "已完成" | "失败" | string;
    result_file_name: string;
    error: string;
    summary: Record<string, unknown>;
    updated_at: string;
    finished_at: string | null;
}

/** 读取任务最新辅助任务；没有记录时接口返回 404，由调用方处理。 */
export function getTaskAssist(taskId: string, kind: string): Promise<TaskAssist> {
    return request<TaskAssist>(
        `/api/my/tasks/${taskId}/assist-tasks/${encodeURIComponent(kind)}`,
    );
}

/** 辅助任务结果文件下载地址。 */
export function taskAssistFileURL(taskId: string, kind: string): string {
    return `/api/my/tasks/${taskId}/assist-tasks/${encodeURIComponent(kind)}/file`;
}

/** 改状态。 */
export function updateMyTaskStatus(id: string, status: string): Promise<{ ok: boolean }> {
    return request<{ ok: boolean }>(`/api/my/tasks/${id}/status`, {
        method: "PATCH",
        body: JSON.stringify({ status }),
    });
}

/** ??????????????????? */
export function updateMyTaskRepo(
    id: string,
    payload: { repo_url: string; default_branch: string },
): Promise<unknown> {
    return request(`/api/my/tasks/${id}/repo`, {
        method: "PATCH",
        body: JSON.stringify(payload),
    });
}

/** 记录一条进展。 */
export function logMyTask(id: string, message: string): Promise<{ ok: boolean }> {
    return request<{ ok: boolean }>(`/api/my/tasks/${id}/log`, {
        method: "POST",
        body: JSON.stringify({ message }),
    });
}

/** 提交结果并完成。产出由服务端按本次执行轮次归档，前端不再传清单。 */
export function completeMyTask(id: string, summary: string): Promise<{ ok: boolean }> {
    return request<{ ok: boolean }>(`/api/my/tasks/${id}/complete`, {
        method: "POST",
        body: JSON.stringify({ summary }),
    });
}

/** 项目经理确认复核：通过 / 返工。 */
export function confirmTaskReview(
    id: string,
    decision: "通过" | "返工",
    comments = "",
): Promise<{ ok: boolean }> {
    return request<{ ok: boolean }>(`/api/my/tasks/${id}/review`, {
        method: "POST",
        body: JSON.stringify({ decision, comments }),
    });
}

export interface TaskSkill {
    name: string;
    version: number | null;
    /** type = 任务类型带的（锁定，不可删）；manual = 任务里自己加的 */
    source?: "type" | "manual";
}

export interface TaskEditPayload {
    name?: string;
    description?: string;
    priority?: string;
    tags?: string[];
    skills?: TaskSkill[];
    stage?: string;
    owner_id?: string;
    plan_start?: string;
    plan_due?: string;
    estimate_hours?: number;
}

/** 编辑任务内容。 */
export function updateMyTask(id: string, payload: TaskEditPayload): Promise<{ ok: boolean }> {
    return request<{ ok: boolean }>(`/api/my/tasks/${id}`, {
        method: "PATCH",
        body: JSON.stringify(payload),
    });
}

export const TASK_TABS: { key: string; label: string }[] = [    { key: "", label: "全部" },
    { key: "未开始", label: "待办" },
    { key: "进行中", label: "进行中" },
    { key: "已延期", label: "已延期" },
    { key: "已完成", label: "已完成" },
];

/** 状态配色。 */export function taskTone(status: string): string {
    switch (status) {
        case "进行中":
            return "border-ink/20 bg-paper-deep text-ink";
        case "已完成":
            return "border-emerald-500/30 bg-emerald-50 text-emerald-700";
        case "已延期":
            return "border-danger/40 bg-danger-soft text-danger";
        case "已废弃":
            return "border-line bg-paper text-ink-faint line-through";
        default:
            return "border-line bg-white text-ink-soft";
    }
}

/** 优先级配色。 */
export function priorityTone(priority: string): string {
    switch (priority) {
        case "P0":
            return "border-danger/40 bg-danger-soft text-danger";
        case "P1":
            return "border-amber-500/40 bg-amber-50 text-amber-700";
        default:
            return "border-line bg-white text-ink-faint";
    }
}

// ---------- 技能与执行 ----------

/** 技能库列表（服务端代理）。 */
export async function listSkills(q = ""): Promise<SkillItem[]> {
    const data = await request<{ items: SkillItem[]; total: number }>(`/api/skills${q ? `?q=${encodeURIComponent(q)}` : ""}`);
    return data.items;
}

/** 技能详情（含版本）。 */
export function getSkillDetail(name: string): Promise<SkillDetail> {
    return request<SkillDetail>(`/api/skills/${encodeURIComponent(name)}`);
}

/** 开始执行（已完成的会重新打开，执行次数 +1）。 */
export function startTask(id: string): Promise<{ attempt: number; reopen: boolean }> {
    return request<{ attempt: number; reopen: boolean }>(`/api/my/tasks/${id}/start`, { method: "POST", body: "{}" });
}

/** 上传产出。 */
export async function uploadArtifact(id: string, file: File): Promise<TaskArtifact> {
    const body = new FormData();
    body.append("file", file);
    return request<TaskArtifact>(`/api/my/tasks/${id}/artifacts`, { method: "POST", body });
}

/** 产出下载地址。 */
export function artifactURL(taskId: string, artifactId: string): string {
    return `/api/my/tasks/${taskId}/artifacts/${artifactId}`;
}

export interface PreviewLink {
    preview_url: string;
    file_url: string;
    expires_in: number;
}

/** 产出在线预览地址（kkFileView）的查询端点。 */
export function artifactPreviewURL(taskId: string, artifactId: string): string {
    return `/api/my/tasks/${taskId}/artifacts/${artifactId}/preview-url`;
}

/** 任务模板在线预览地址（kkFileView）的查询端点。 */
export function templatePreviewURL(taskId: string): string {
    return `/api/my/tasks/${taskId}/template/preview-url`;
}

/** 新增子任务（仅任务负责人）。 */
export function createSubtask(taskId: string, title: string): Promise<Subtask> {
    return request<Subtask>(`/api/my/tasks/${taskId}/subtasks`, {
        method: "POST",
        body: JSON.stringify({ title }),
    });
}

/** 更新子任务：改标题或勾选（仅任务负责人）。 */
export function updateSubtask(taskId: string, id: string, payload: { title?: string; done?: boolean }): Promise<Subtask> {
    return request<Subtask>(`/api/my/tasks/${taskId}/subtasks/${id}`, {
        method: "PATCH",
        body: JSON.stringify(payload),
    });
}

/** 删除子任务（仅任务负责人）。 */
export function deleteSubtask(taskId: string, id: string): Promise<{ ok: boolean }> {
    return request<{ ok: boolean }>(`/api/my/tasks/${taskId}/subtasks/${id}`, { method: "DELETE" });
}

/** 工时确认建议。 */
export function getTimesheet(id: string): Promise<TimesheetInfo> {
    return request<TimesheetInfo>(`/api/my/tasks/${id}/timesheet`);
}

/** 确认工时。 */
export function saveTimesheet(id: string, items: { date: string; hours: number }[]): Promise<{ total: number; days: number; rate: number }> {
    return request<{ total: number; days: number; rate: number }>(`/api/my/tasks/${id}/timesheet`, {
        method: "POST",
        body: JSON.stringify({ items }),
    });
}


/** 技能输入文件。 */
export interface SkillInputFile {
    id: string;
    name: string;
    content_type: string;
    size: number;
    uploaded_by: string;
    created_at: string;
    deleted: boolean;
}

/** 一次技能输入补充请求。 */
export interface SkillInputRequest {
    id: string;
    task_id: string;
    round: number;
    status: "待补充" | "已提交";
    message: string;
    note: string;
    created_at: string;
    submitted_at: string | null;
    submitted_by: string;
    files: SkillInputFile[];
}

export interface SkillInputList {
    task_id: string;
    agent_state: string;
    input_request_id: string;
    requests: SkillInputRequest[];
}

/** 切换任务执行方式：agent / human。 */
export function setTaskExecutionMode(id: string, mode: "agent" | "human"): Promise<{ ok: boolean }> {
    return request<{ ok: boolean }>(`/api/tasks/${id}/execution-mode`, {
        method: "PATCH",
        body: JSON.stringify({ mode }),
    });
}

/** 负责人确认单个产出，异步上传文件管理。 */
export function confirmTaskArtifact(taskId: string, artifactId: string): Promise<TaskArtifact> {
    return request<TaskArtifact>(`/api/my/tasks/${taskId}/artifacts/${artifactId}/confirm`, {
        method: "POST",
    });
}

/** 负责人一键确认当前轮次全部待确认产出。 */
export function confirmAllTaskArtifacts(taskId: string): Promise<{ confirmed: number }> {
    return request<{ confirmed: number }>(`/api/my/tasks/${taskId}/artifacts/confirm-all`, {
        method: "POST",
    });
}

/** 通用任务重启：轮次 +1，重新进入执行。 */
export function restartTask(taskId: string): Promise<{ attempt: number }> {
    return request<{ attempt: number }>(`/api/my/tasks/${taskId}/restart`, {
        method: "POST",
    });
}

/** 暂不重启任务。 */
export function dismissTaskRestart(taskId: string): Promise<{ ok: boolean }> {
    return request<{ ok: boolean }>(`/api/my/tasks/${taskId}/restart/dismiss`, {
        method: "POST",
    });
}

/** 任务技能输入轮次。 */
export function listSkillInputs(id: string): Promise<SkillInputList> {
    return request<SkillInputList>(`/api/tasks/${id}/skill-inputs`);
}

/** 提交技能输入并继续执行。 */
export function submitSkillInput(
    taskId: string,
    requestId: string,
    note: string,
    files: File[],
): Promise<{ ok: boolean }> {
    const form = new FormData();
    form.set("note", note);
    files.forEach((file) => form.append("files", file));
    return request<{ ok: boolean }>(`/api/tasks/${taskId}/skill-inputs/${requestId}/submit`, {
        method: "POST",
        body: form,
    });
}

/** 退回返工：提交意见与参考文件，任务会重新执行。 */
export function reworkTask(
    taskId: string,
    note: string,
    files: File[],
): Promise<{ ok: boolean; attempt: number }> {
    const form = new FormData();
    form.set("note", note);
    files.forEach((file) => form.append("files", file));
    return request<{ ok: boolean; attempt: number }>(`/api/my/tasks/${taskId}/rework`, {
        method: "POST",
        body: form,
    });
}

/** 技能输入文件下载地址。 */
export function skillInputFileURL(taskId: string, fileId: string): string {
    return `/api/tasks/${taskId}/skill-inputs/files/${fileId}`;
}

/** 任务对话消息。 */
export interface ChatMessage {
    id: string;
    role: "user" | "assistant";
    source: "chat" | "execution";
    content: string;
    job_status: string;
    job_error: string;
    /** chat = 快速回答，workspace = 工作区执行，save = 保存产出 */
    route: string;
    created_by: string;
    created_at: string;
}

export interface TaskConversation {
    can_chat: boolean;
    busy: boolean;
    messages: ChatMessage[];
}

export function getTaskConversation(id: string): Promise<TaskConversation> {
    return request<TaskConversation>(`/api/my/tasks/${id}/conversation`);
}

export function sendTaskChatMessage(id: string, content: string): Promise<{ message_id: string; job_id: string }> {
    return request<{ message_id: string; job_id: string }>(`/api/my/tasks/${id}/conversation/messages`, {
        method: "POST",
        body: JSON.stringify({ content }),
    });
}

export function saveTaskChatArtifact(id: string): Promise<{ job_id: string }> {
    return request<{ job_id: string }>(`/api/my/tasks/${id}/conversation/save`, { method: "POST" });
}
/** 开发任务包（TT18 编码 / TT19 自测试）。 */
export interface TaskPackageAcceptance {
    text: string;
    done?: boolean;
}

export interface TaskPackageStep {
    text: string;
    done?: boolean;
}

export interface TaskPackage {
    id: string;
    task_id: string;
    seq: number;
    module_name: string;
    module_path: string;
    scope: { allow?: string[]; deny?: string[] };
    requirements: { title?: string; content?: string; source?: string }[] | string[];
    design: { title?: string; content?: string; source?: string }[] | string[];
    stack: { language?: string; framework?: string; build?: string; test?: string };
    steps: TaskPackageStep[];
    acceptance: TaskPackageAcceptance[];
    status: "待执行" | "执行中" | "已完成";
    status_description: string;
    status_updated_at: string;
    created_by: string;
    created_by_name: string;
    created_at: string;
    updated_at: string;
}

export interface TaskPackageList {
    items: TaskPackage[];
    total: number;
    completed: number;
}

export function listTaskPackages(taskId: string): Promise<TaskPackageList> {
    return request<TaskPackageList>(`/api/my/tasks/${taskId}/packages`);
}

export function generateTaskPackages(taskId: string, replace = false): Promise<TaskPackageList> {
    return request<TaskPackageList>(`/api/my/tasks/${taskId}/packages/generate`, {
        method: "POST",
        body: JSON.stringify({ replace }),
    });
}

export function createTaskPackage(
    taskId: string,
    payload: { module_name: string; module_path?: string; acceptance?: TaskPackageAcceptance[] },
): Promise<TaskPackage> {
    return request<TaskPackage>(`/api/my/tasks/${taskId}/packages`, {
        method: "POST",
        body: JSON.stringify({
            module_name: payload.module_name,
            module_path: payload.module_path ?? "",
            scope: { allow: payload.module_path ? [payload.module_path] : [], deny: [] },
            acceptance: (payload.acceptance ?? [{ text: "构建通过", done: false }, { text: "相关测试通过", done: false }]),
            steps: [
                { text: "确认实现方案", done: false },
                { text: "完成开发与自测", done: false },
                { text: "联调验证", done: false },
                { text: "提交任务包", done: false },
            ],
        }),
    });
}

export function updateTaskPackage(
    taskId: string,
    packageId: string,
    payload: Partial<{
        module_name: string;
        module_path: string;
        scope: TaskPackage["scope"];
        steps: TaskPackageStep[];
        acceptance: TaskPackageAcceptance[];
        status: TaskPackage["status"];
        status_description: string;
    }>,
): Promise<TaskPackage> {
    return request<TaskPackage>(`/api/my/tasks/${taskId}/packages/${packageId}`, {
        method: "PATCH",
        body: JSON.stringify(payload),
    });
}

export function deleteTaskPackage(taskId: string, packageId: string): Promise<{ ok: boolean }> {
    return request<{ ok: boolean }>(`/api/my/tasks/${taskId}/packages/${packageId}`, { method: "DELETE" });
}

/** 导出任务包（markdown）下载地址。 */
export function taskPackageExportURL(taskId: string, packageId: string, format: "md" | "json" = "md"): string {
    return `/api/my/tasks/${taskId}/packages/${packageId}/export?format=${format}`;
}
