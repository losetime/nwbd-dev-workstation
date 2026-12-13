<script setup lang="ts">
/** 系统管理 · 任务类型。调用时机：维护任务类型、归档阶段/目录、默认技能与启停。 */
import { computed, onMounted, ref } from "vue";

import {
    createTaskType,
    deleteTaskType,
    listSkills,
    listTaskTypes,
    previewTaskTypeDependency,
    setTaskTypeStatus,
    updateTaskType,
    type DependencyImpact,
    type SkillItem,
    type TaskTypeOption,
    type TaskTypePayload,
} from "@/@api/tasks";
import { ApiError } from "@/@api/http";
import ConfirmDialog from "@/components/ui/ConfirmDialog.vue";
import Modal from "@/components/ui/Modal.vue";
import SkillMultiSelect from "@/components/ui/SkillMultiSelect.vue";
import TaskTypeMultiSelect from "@/components/ui/TaskTypeMultiSelect.vue";
import { useToast } from "@/composables/useToast";
import { PROJECT_ROLES } from "@/utils/project";

const toast = useToast();

const STAGES = [
    "〇 售前与合同签订",
    "一 立项与策划",
    "二 需求分析",
    "三 设计开发",
    "四 试制",
    "五 试验",
    "六 鉴定与定型",
    "七 采购与外包",
    "八 生产",
    "九 检验与放行",
    "十 交付与售后",
    "十一 软件专项（贯穿全周期）",
    "十二 项目收尾与归档",
    "部门公共/其他",
];

const loading = ref(true);
const error = ref("");
const items = ref<TaskTypeOption[]>([]);
const skills = ref<SkillItem[]>([]);
const query = ref("");

/** 推荐平台：固定下拉，按 Agent 类型分组；value 是脚本识别用的平台标识。 */
const PLATFORM_GROUPS = [
    {
        label: "通用 Agent",
        options: [
            { value: "deepseek-harness", label: "DeepSeek Harness" },
            { value: "workbuddy", label: "WorkBuddy" },
            { value: "kimi-agent", label: "Kimi Agent" },
            { value: "minimax-agent", label: "MiniMax Agent" },
        ],
    },
    {
        label: "编码 Agent",
        options: [
            { value: "claude-code", label: "Claude Code" },
            { value: "codex", label: "Codex" },
            { value: "opencode", label: "OpenCode" },
            { value: "cursor-agent", label: "Cursor Agent" },
            { value: "cline", label: "Cline" },
            { value: "kiro", label: "Kiro" },
        ],
    },
];

/** 推荐模型：按下厂商分组，value 存模型系列名，比较时按包含匹配。 */
const MODEL_GROUPS = [
    { label: "国外", options: ["gpt", "claude", "gemini", "llama", "mistral", "grok", "granite"] },
    { label: "国内", options: ["glm", "deepseek", "qwen", "ernie", "hunyuan", "kimi", "minimax", "baichuan", "spark", "doubao", "ling", "yi", "mimo"] },
];

const platformValues = new Set(PLATFORM_GROUPS.flatMap((g) => g.options.map((o) => o.value)));
const modelValues = new Set(MODEL_GROUPS.flatMap((g) => g.options));

const filtered = computed(() => {
    const q = query.value.trim().toLowerCase();
    if (!q) return items.value;
    return items.value.filter((t) =>
        [t.code, t.name, t.group_name, t.default_project_role || "", (t.depends_on || []).join(" "), t.archive_stage, t.archive_folder, t.recommended_platform, t.recommended_model].some((v) =>
            v.toLowerCase().includes(q),
        ),
    );
});

const formOpen = ref(false);
const editing = ref<TaskTypeOption | null>(null);
const saving = ref(false);
const formError = ref("");
const form = ref<TaskTypePayload>(emptyForm());

/** 前置任务候选：只能是项目任务，且不能选自己。 */
const dependencyOptions = computed(() =>
    items.value
        .filter((t) => t.group_name === "项目任务" && t.code !== editing.value?.code)
        .map((t) => ({ code: t.code, name: t.name })),
);

function dependencyLabel(t: TaskTypeOption): string {
    return (t.depends_on || [])
        .map((code) => {
            const item = items.value.find((x) => x.code === code);
            return item ? `${code} ${item.name}` : code;
        })
        .join("、");
}

const deleteOpen = ref(false);
const deleteTarget = ref<TaskTypeOption | null>(null);

// 前置依赖变更两步确认：先确认“会影响已下发任务”，再看影响清单后确认执行
const depConfirmOpen = ref(false);
const impactOpen = ref(false);
const impact = ref<DependencyImpact | null>(null);
const impactLoading = ref(false);

function emptyForm(): TaskTypePayload {
    return {
        name: "",
        group_name: "项目任务",
        description: "",
        archive_stage: "二 需求分析",
        archive_folder: "",
        archive_target: "project",
        archive_note: "",
        recommended_platform: "",
        recommended_model: "",
        default_project_role: "",
        template_path: "",
        depends_on: [],
        sort_order: 999,
        skills: [],
    };
}

async function load(): Promise<void> {
    loading.value = true;
    error.value = "";
    try {
        items.value = await listTaskTypes(true);
    } catch (err) {
        error.value = err instanceof Error ? err.message : "加载失败";
    } finally {
        loading.value = false;
    }
}

function openCreate(): void {
    editing.value = null;
    form.value = emptyForm();
    formError.value = "";
    formOpen.value = true;
}

function openEdit(t: TaskTypeOption): void {
    editing.value = t;
    form.value = {
        name: t.name,
        group_name: t.group_name,
        description: t.description,
        archive_stage: t.archive_stage,
        archive_folder: t.archive_folder,
        archive_target: t.archive_target,
        archive_note: t.archive_note,
        recommended_platform: t.recommended_platform,
        recommended_model: t.recommended_model,
        default_project_role: t.default_project_role || "",
        template_path: t.template_path || "",
        depends_on: [...(t.depends_on || [])],
        sort_order: t.sort_order,
        skills: t.skills.map((s) => ({ name: s.name, version: s.version })),
    };
    formError.value = "";
    formOpen.value = true;
}

/** 忽略顺序与空白地比较两个编码集合。 */
function sameCodeSet(a: string[], b: string[]): boolean {
    const norm = (xs: string[]) => [...new Set(xs.map((x) => x.trim()).filter(Boolean))].sort();
    const x = norm(a);
    const y = norm(b);
    return x.length === y.length && x.every((v, idx) => v === y[idx]);
}

/** 前置依赖是否被改动（只有改动才走两步确认）。 */
function dependsOnChanged(): boolean {
    if (!editing.value) return false;
    return !sameCodeSet(editing.value.depends_on || [], form.value.depends_on || []);
}

async function submit(): Promise<void> {
    const f = form.value;
    if (!f.name.trim()) {
        formError.value = "任务类型名称必填";
        return;
    }
    if (!f.archive_stage || !f.archive_folder.trim()) {
        formError.value = "归档阶段和归档目录必填";
        return;
    }
    formError.value = "";
    if (dependsOnChanged()) {
        // 第 1 次确认：告知会影响已下发的任务
        depConfirmOpen.value = true;
        return;
    }
    await doSave(f);
}

/** 第 1 次确认后：拉影响清单（后端只读预检）。 */
async function loadImpact(): Promise<void> {
    const code = editing.value?.code;
    if (!code) return;
    impactOpen.value = true;
    impactLoading.value = true;
    impact.value = null;
    try {
        impact.value = await previewTaskTypeDependency(code, form.value.depends_on);
    } catch (err) {
        impactOpen.value = false;
        toast.error(err instanceof Error ? err.message : "计算影响清单失败");
    } finally {
        impactLoading.value = false;
    }
}

function onDepConfirm(): void {
    depConfirmOpen.value = false;
    void loadImpact();
}

/** 第 2 次确认：带上清单指纹执行（中止并废弃受影响任务 + 保存依赖）。 */
async function confirmImpact(): Promise<void> {
    const fingerprint = impact.value?.fingerprint;
    impactOpen.value = false;
    if (!fingerprint) return;
    await doSave(form.value, { confirm: true, previewFingerprint: fingerprint });
}

async function doSave(
    f: TaskTypePayload,
    opts?: { confirm?: boolean; previewFingerprint?: string },
): Promise<void> {
    saving.value = true;
    formError.value = "";
    try {
        if (editing.value) {
            await updateTaskType(editing.value.code, {
                ...f,
                confirm: opts?.confirm ?? false,
                preview_fingerprint: opts?.previewFingerprint ?? "",
            });
            const impactNow = impact.value;
            if (opts?.confirm && impactNow) {
                const parts = [
                    `停止并废弃 ${impactNow.stop_and_void.length} 条`,
                    `废弃 ${impactNow.void.length} 条`,
                ];
                if (impactNow.untouched.length) {
                    parts.push(`另有 ${impactNow.untouched.length} 条不受影响`);
                }
                toast.success(`已修改前置依赖：${parts.join("、")}`);
            } else {
                toast.success("任务类型已保存");
            }
            impact.value = null;
        } else {
            await createTaskType(f);
            toast.success("任务类型已创建");
        }
        formOpen.value = false;
        impactOpen.value = false;
        depConfirmOpen.value = false;
        await load();
    } catch (err) {
        if (err instanceof ApiError && err.code === "DEPENDENCY_IMPACT_CHANGED") {
            // 看清单到点确认之间任务状态变了：刷新清单，让用户重新确认
            toast.error("任务状态已变化，已刷新影响清单，请重新确认");
            await loadImpact();
            return;
        }
        if (err instanceof ApiError && err.code === "DEPENDENCY_CHANGE_CONFIRM_REQUIRED") {
            // 后端检测到依赖变化但没带确认（例如别处改动过）：回到第 1 步
            depConfirmOpen.value = true;
            return;
        }
        formError.value = err instanceof Error ? err.message : "保存失败";
    } finally {
        saving.value = false;
    }
}

async function toggle(t: TaskTypeOption): Promise<void> {
    try {
        await setTaskTypeStatus(t.code, !t.enabled);
        toast.success(t.enabled ? `已停用「${t.name}」` : `已启用「${t.name}」`);
        await load();
    } catch (err) {
        toast.error(err instanceof Error ? err.message : "更新状态失败");
    }
}

function askDelete(t: TaskTypeOption): void {
    deleteTarget.value = t;
    deleteOpen.value = true;
}

async function confirmDelete(): Promise<void> {
    const t = deleteTarget.value;
    if (!t) return;
    try {
        await deleteTaskType(t.code);
        toast.success(`已删除「${t.name}」`);
        await load();
    } catch (err) {
        toast.error(err instanceof Error ? err.message : "删除失败");
    } finally {
        deleteOpen.value = false;
        deleteTarget.value = null;
    }
}

function fmtDateTime(value?: string | null): string {
    if (!value) return "—";
    const d = new Date(value);
    if (Number.isNaN(d.getTime())) return "—";
    const pad = (n: number) => String(n).padStart(2, "0");
    return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

onMounted(() => {
    void load();
    void listSkills()
        .then((list) => (skills.value = list))
        .catch(() => (skills.value = []));
});
</script>

<template>
    <section class="mx-auto max-w-[1480px]">
        <header class="flex flex-wrap items-end justify-between gap-3">
            <div>
                <p class="text-[11.5px] text-ink-faint">
                    维护任务类型、归档阶段/目录、默认技能与推荐平台/模型；日常任务与项目任务都从这里下发。
                </p>
            </div>
            <div class="flex flex-wrap items-center gap-2">
                <input
                    v-model="query"
                    class="field !w-[220px] !py-1.5 !text-[12.5px]"
                    placeholder="搜索编号 / 名称 / 分类"
                    type="text"
                />
                <button class="btn-solid !py-1.5 text-[12px]" type="button" @click="openCreate">+ 新增类型</button>
            </div>
        </header>

        <p v-if="error" class="rounded-md mt-3 border border-danger/30 bg-danger-soft/60 px-4 py-2 text-[12px] text-danger">{{ error }}</p>

        <div class="mt-4 shell-card">
            <div v-if="loading" class="px-5 py-16 text-center text-[12.5px] text-ink-faint">正在加载…</div>
            <div v-else-if="!filtered.length" class="px-5 py-16 text-center text-[12.5px] text-ink-faint">没有匹配的任务类型</div>
            <div v-else class="overflow-x-auto">
                <table class="w-full min-w-[1380px] text-[12px]">
                    <thead class="border-b border-line bg-[#f8fbfe] text-left text-[10.5px] tracking-[0.06em] text-ink-faint uppercase">
                        <tr>
                            <th class="whitespace-nowrap px-3 py-2 font-medium">编号</th>
                            <th class="whitespace-nowrap px-3 py-2 font-medium">组别</th>
                            <th class="whitespace-nowrap px-3 py-2 font-medium">默认岗位</th>
                            <th class="whitespace-nowrap px-3 py-2 font-medium">前置任务</th>
                            <th class="whitespace-nowrap px-3 py-2 font-medium">类型名称</th>
                            <th class="whitespace-nowrap px-3 py-2 font-medium">任务说明</th>
                            <th class="whitespace-nowrap px-3 py-2 font-medium">归档阶段 / 目录</th>
                            <th class="whitespace-nowrap px-3 py-2 font-medium">默认技能</th>
                            <th class="whitespace-nowrap px-3 py-2 font-medium">推荐平台</th>
                            <th class="whitespace-nowrap px-3 py-2 font-medium">推荐模型</th>
                            <th class="whitespace-nowrap px-3 py-2 font-medium">状态</th>
                            <th class="whitespace-nowrap px-3 py-2 font-medium">更新时间</th>
                            <th class="whitespace-nowrap px-3 py-2 font-medium"></th>
                        </tr>
                    </thead>
                    <tbody class="divide-y divide-line">
                        <tr v-for="t in filtered" :key="t.code" class="bg-white hover:bg-paper">
                            <td class="whitespace-nowrap px-3 py-2 font-mono text-[11px] text-ink-faint">{{ t.code }}</td>
                            <td class="whitespace-nowrap px-3 py-2">
                                <span class="rounded border border-line bg-paper px-1.5 py-0.5 text-[10.5px] text-ink-soft">{{ t.group_name }}</span>
                            </td>
                            <td class="whitespace-nowrap px-3 py-2">
                                <span
                                    v-if="t.default_project_role"
                                    class="rounded border border-line bg-white px-1.5 py-0.5 text-[10.5px] text-ink-soft"
                                >{{ t.default_project_role }}</span>
                                <span v-else class="text-[11px] text-ink-faint">—</span>
                            </td>
                            <td class="max-w-[210px] px-3 py-2 text-[11px] text-ink-soft">
                                <span v-if="t.depends_on?.length" class="line-clamp-2" :title="dependencyLabel(t)">
                                    {{ dependencyLabel(t) }}
                                </span>
                                <span v-else class="text-ink-faint">—</span>
                            </td>
                            <td class="max-w-[145px] truncate px-3 py-2 text-ink" :title="t.name">{{ t.name }}</td>
                            <td class="w-[122px] min-w-[122px] px-3 py-2 text-ink-soft">
                                <span class="line-clamp-2">{{ t.description || "—" }}</span>
                            </td>
                            <td class="px-3 py-2 text-ink-soft">
                                <span class="block whitespace-nowrap text-[11px]">{{ t.archive_stage }}</span>
                                <span class="block whitespace-nowrap text-[10.5px] text-ink-faint">
                                    {{ t.archive_target === "public" ? `公共空间 / ${t.archive_folder}` : t.archive_folder }}
                                </span>
                            </td>
                            <td class="px-3 py-2">
                                <div class="flex flex-wrap gap-1">
                                    <span
                                        v-for="s in t.skills"
                                        :key="s.name"
                                        class="rounded whitespace-nowrap border border-line bg-paper px-1.5 py-0.5 font-mono text-[10px] text-ink-soft"
                                    >{{ s.name }}</span>
                                    <span v-if="!t.skills.length" class="text-[11px] text-ink-faint">—</span>
                                </div>
                            </td>
                            <td class="whitespace-nowrap px-3 py-2">
                                <span
                                    v-if="t.recommended_platform"
                                    class="rounded border border-line bg-paper px-1 py-0.5 font-mono text-[10px] text-ink-soft"
                                >{{ t.recommended_platform }}</span>
                                <span v-else class="text-[11px] text-ink-faint">—</span>
                            </td>
                            <td class="max-w-[140px] truncate px-3 py-2">
                                <span v-if="t.recommended_model" class="font-mono text-[11px] text-ink-soft" :title="t.recommended_model">{{ t.recommended_model }}</span>
                                <span v-else class="text-[11px] text-ink-faint">—</span>
                            </td>
                            <td class="whitespace-nowrap px-3 py-2">
                                <span
                                    class="rounded border px-1.5 py-0.5 text-[10.5px]"
                                    :class="t.enabled ? 'border-emerald-600/30 bg-emerald-50 text-emerald-700' : 'border-line bg-paper text-ink-faint'"
                                >
                                    {{ t.enabled ? "启用" : "停用" }}
                                </span>
                            </td>
                            <td class="whitespace-nowrap px-3 py-2 text-[10.5px] text-ink-faint">{{ fmtDateTime(t.updated_at) }}</td>
                            <td class="whitespace-nowrap px-3 py-2 text-right">
                                <button class="btn-ghost !px-1.5 !py-0.5 text-[11px]" type="button" @click="openEdit(t)">编辑</button>
                                <button class="btn-ghost !px-1.5 !py-0.5 text-[11px]" type="button" @click="toggle(t)">
                                    {{ t.enabled ? "停用" : "启用" }}
                                </button>
                                <button class="btn-ghost !px-1.5 !py-0.5 text-[11px] !text-danger" type="button" @click="askDelete(t)">删除</button>
                            </td>
                        </tr>
                    </tbody>
                </table>
            </div>
        </div>

        <Modal :open="formOpen" :title="editing ? `编辑 ${editing.code}` : '新增任务类型'" width="760px" @close="formOpen = false">
            <div class="grid gap-3 sm:grid-cols-2">
                <label class="flex flex-col gap-1">
                    <span class="label !mb-0">组别</span>
                    <select v-model="form.group_name" class="field">
                        <option value="日常任务">日常任务</option>
                        <option value="项目任务">项目任务</option>
                    </select>
                </label>
                <label class="flex flex-col gap-1">
                    <span class="label !mb-0">类型名称 <b class="text-danger">*</b></span>
                    <input v-model="form.name" class="field" placeholder="如 需求规格说明书文档" />
                </label>
                <label class="flex flex-col gap-1">
                    <span class="label !mb-0">默认岗位</span>
                    <select v-model="form.default_project_role" class="field">
                        <option value="">未配置</option>
                        <option v-for="role in PROJECT_ROLES" :key="role" :value="role">{{ role }}</option>
                    </select>
                </label>
                <div v-if="form.group_name === '项目任务'" class="flex flex-col gap-1 sm:col-span-2">
                    <span class="label !mb-0">前置任务</span>
                    <TaskTypeMultiSelect
                        v-model="form.depends_on"
                        :options="dependencyOptions"
                        placeholder="不设置（前置全部完成后才下发）"
                    />
                    <span class="text-[10px] text-ink-faint">
                        前置任务全部完成后才下发。当前阶段直接下发，后续阶段会先生成待确认提议。
                    </span>
                </div>
                <label class="flex flex-col gap-1 sm:col-span-2">
                    <span class="label !mb-0">任务说明</span>
                    <textarea v-model="form.description" class="field h-16 resize-none" placeholder="这类任务要做什么" />
                </label>
                <label class="flex flex-col gap-1">
                    <span class="label !mb-0">归档阶段 <b class="text-danger">*</b></span>
                    <select v-model="form.archive_stage" class="field">
                        <option v-for="s in STAGES" :key="s" :value="s">{{ s }}</option>
                    </select>
                </label>
                <label class="flex flex-col gap-1">
                    <span class="label !mb-0">归档目标</span>
                    <select v-model="form.archive_target" class="field">
                        <option value="project">项目目录</option>
                        <option value="public">公共空间</option>
                    </select>
                </label>
                <label class="flex flex-col gap-1">
                    <span class="label !mb-0">归档目录 <b class="text-danger">*</b></span>
                    <input
                        v-model="form.archive_folder"
                        class="field"
                        :placeholder="form.archive_target === 'public' ? '如 研发部' : '如 需求分析'"
                    />
                </label>
                <label class="flex flex-col gap-1">
                    <span class="label !mb-0">排序</span>
                    <input v-model.number="form.sort_order" class="field" type="number" />
                </label>
                <label class="flex flex-col gap-1 sm:col-span-2">
                    <span class="label !mb-0">归档说明</span>
                    <input v-model="form.archive_note" class="field" placeholder="这类产出通常包含什么" />
                </label>
                <label class="flex flex-col gap-1 sm:col-span-2">
                    <span class="label !mb-0">任务模板（可选）</span>
                    <input
                        v-model="form.template_path"
                        class="field"
                        placeholder="Nextcloud 路径，如 研发工作台文件模板/软件需求分析-模板.docx"
                    />
                    <span class="text-[10.5px] text-ink-faint">下发任务时提醒负责人下载；留空表示没有模板。</span>
                </label>
                <label class="flex flex-col gap-1">
                    <span class="label !mb-0">推荐平台</span>
                    <select v-model="form.recommended_platform" class="field">
                        <option value="">不限制</option>
                        <option v-if="form.recommended_platform && !platformValues.has(form.recommended_platform)" :value="form.recommended_platform">
                            {{ form.recommended_platform }}（已有值）
                        </option>
                        <optgroup v-for="g in PLATFORM_GROUPS" :key="g.label" :label="g.label">
                            <option v-for="o in g.options" :key="o.value" :value="o.value">{{ o.label }}</option>
                        </optgroup>
                    </select>
                </label>
                <label class="flex flex-col gap-1">
                    <span class="label !mb-0">推荐模型</span>
                    <select v-model="form.recommended_model" class="field">
                        <option value="">不限制</option>
                        <option v-if="form.recommended_model && !modelValues.has(form.recommended_model)" :value="form.recommended_model">
                            {{ form.recommended_model }}（已有值）
                        </option>
                        <optgroup v-for="g in MODEL_GROUPS" :key="g.label" :label="g.label">
                            <option v-for="m in g.options" :key="m" :value="m">{{ m }}</option>
                        </optgroup>
                    </select>
                </label>
                <div class="flex flex-col gap-1 sm:col-span-2">
                    <span class="label !mb-0">默认技能（下发时自动带上，任务里不可删除）</span>
                    <SkillMultiSelect v-model="form.skills" :options="skills" placeholder="不绑定（可多选）" />
                </div>
            </div>
            <p class="mt-2 text-[10.5px] leading-relaxed text-ink-faint">
                编号自动生成且不可修改；已下发任务的类型名称、归档目录与推荐平台/模型不受后续修改影响。
            </p>
            <p v-if="formError" class="rounded-md mt-3 border border-danger/30 bg-danger-soft/60 px-3 py-2 text-[12px] text-danger">{{ formError }}</p>
            <template #footer>
                <button class="btn-quiet" type="button" @click="formOpen = false">取消</button>
                <button class="btn-solid" type="button" :disabled="saving" @click="submit">{{ saving ? "保存中…" : "保存" }}</button>
            </template>
        </Modal>

        <ConfirmDialog
            :open="depConfirmOpen"
            title="修改前置依赖"
            message="前置依赖修改会影响项目中已经下发的任务，确认修改吗？"
            confirm-text="确认修改"
            @confirm="onDepConfirm"
            @cancel="depConfirmOpen = false"
        />

        <Modal :open="impactOpen" title="前置依赖变更影响清单" width="760px" @close="impactOpen = false">
            <p class="text-[12px] text-ink-soft">
                确认后，下列任务将被废弃；依赖满足后按既有流程重新下发（当前阶段直接下发，跨阶段的会先出提案待项目经理确认）。
            </p>

            <div v-if="impactLoading" class="mt-3 text-[12px] text-ink-faint">正在计算影响清单…</div>

            <div v-else class="mt-3 space-y-3">
                <div v-if="impact?.stop_and_void?.length">
                    <div class="mb-1 flex items-center gap-2 text-[12.5px]">
                        <span class="rounded border border-amber-500/40 bg-amber-50 px-1.5 py-0.5 text-[10.5px] text-amber-700">停止并废弃</span>
                        <span class="text-ink-faint">{{ impact.stop_and_void.length }} 条（正在执行，确认后先中止执行）</span>
                    </div>
                    <ul class="divide-y divide-line rounded-md border border-line">
                        <li
                            v-for="t in impact.stop_and_void"
                            :key="t.task_id"
                            class="flex flex-wrap items-center gap-x-3 gap-y-1 px-3 py-2 text-[12px]"
                        >
                            <span class="text-ink">{{ t.project_name }}</span>
                            <span class="text-ink-soft">/ {{ t.name }}</span>
                            <span class="text-[11px] text-ink-faint">负责人 {{ t.owner_name || "—" }}</span>
                            <span class="text-[11px] text-ink-faint">第 {{ t.attempt + 1 }} 次执行</span>
                            <span class="ml-auto rounded border border-line bg-paper px-1.5 py-0.5 text-[10.5px] text-ink-soft">{{ t.status }}</span>
                        </li>
                    </ul>
                </div>

                <div v-if="impact?.void?.length">
                    <div class="mb-1 flex items-center gap-2 text-[12.5px]">
                        <span class="rounded border border-line bg-paper px-1.5 py-0.5 text-[10.5px] text-ink-soft">废弃</span>
                        <span class="text-ink-faint">{{ impact.void.length }} 条</span>
                    </div>
                    <ul class="divide-y divide-line rounded-md border border-line">
                        <li
                            v-for="t in impact.void"
                            :key="t.task_id"
                            class="flex flex-wrap items-center gap-x-3 gap-y-1 px-3 py-2 text-[12px]"
                        >
                            <span class="text-ink">{{ t.project_name }}</span>
                            <span class="text-ink-soft">/ {{ t.name }}</span>
                            <span class="text-[11px] text-ink-faint">负责人 {{ t.owner_name || "—" }}</span>
                            <span class="ml-auto rounded border border-line bg-paper px-1.5 py-0.5 text-[10.5px] text-ink-soft">{{ t.status }}</span>
                        </li>
                    </ul>
                </div>

                <p v-if="impact?.untouched?.length" class="text-[11px] text-ink-faint">
                    另有 {{ impact.untouched.length }} 条任务所在项目的前置依赖已满足，不受影响。
                </p>

                <p
                    v-if="!impact?.stop_and_void?.length && !impact?.void?.length"
                    class="text-[12px] text-ink-faint"
                >
                    没有受影响的任务，确认后将直接保存前置依赖。
                </p>
            </div>

            <template #footer>
                <button class="btn-quiet" type="button" @click="impactOpen = false">取消</button>
                <button class="btn-solid" type="button" :disabled="saving || impactLoading" @click="confirmImpact">
                    {{ saving ? "处理中…" : "确认执行" }}
                </button>
            </template>
        </Modal>

        <ConfirmDialog
            :open="deleteOpen"
            title="删除任务类型"
            :message="`确定删除「${deleteTarget?.name || ''}」吗？已有任务使用该类型时只能停用。`"
            confirm-text="删除"
            tone="danger"
            @confirm="confirmDelete"
            @cancel="deleteOpen = false"
        />
    </section>
</template>
