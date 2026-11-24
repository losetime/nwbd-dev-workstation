<script setup lang="ts">
/** 资源视图：研发部人员投入、在办任务与释放日期（仅部门经理）。 */
import { computed, onMounted, ref } from "vue";
import { useRouter } from "vue-router";

import {
    getPersonCalendar,
    listPersonTasks,
    listResources,
    type ResourcePerson,
    type ResourceSummary,
    type ResourceTask,
} from "@/@api/resources";
import Modal from "@/components/ui/Modal.vue";
import ResourceCalendar from "@/components/ResourceCalendar.vue";

const router = useRouter();

const loading = ref(true);
const error = ref("");
function currentMonth(): string {
    const now = new Date();
    return `${now.getFullYear()}-${String(now.getMonth() + 1).padStart(2, "0")}`;
}

const month = ref(currentMonth());
const summary = ref<ResourceSummary>({
    people: 0,
    assignments: 0,
    open_tasks: 0,
    overdue: 0,
    month: month.value,
    workdays: 0,
    standard_hours: 0,
    avg_completion: null,
    completion_people: 0,
    avg_saturation: 0,
    zero_hours: 0,
    overload: 0,
    low_load: 0,
});
const people = ref<ResourcePerson[]>([]);
const keyword = ref("");

const modal = ref("");
const modalError = ref("");
const current = ref<ResourcePerson | null>(null);
const tasks = ref<ResourceTask[]>([]);
const tasksLoading = ref(false);

const filtered = computed(() => {
    const q = keyword.value.trim().toLowerCase();
    const list = q ? people.value.filter((p) => p.name.toLowerCase().includes(q)) : [...people.value];
    return list.sort((a, b) => {
        if (!a.release_date && !b.release_date) return a.name.localeCompare(b.name, "zh-CN");
        if (!a.release_date) return 1;
        if (!b.release_date) return -1;
        if (a.release_date !== b.release_date) return a.release_date < b.release_date ? -1 : 1;
        return a.name.localeCompare(b.name, "zh-CN");
    });
});

function fmtDay(value?: string | null): string {
    return value ? String(value).slice(0, 10) : "—";
}

function completionClass(value: number | null): string {
    if (value === null) return "text-ink-faint";
    if (value >= 80) return "text-emerald-700";
    if (value >= 50) return "text-amber-700";
    return "text-accent";
}

function saturationClass(value: number): string {
    if (value > 100) return "text-accent";
    if (value < 50) return "text-ink-faint";
    return "text-ink";
}

function onMonthChange(): void {
    void load();
}

async function load(): Promise<void> {
    loading.value = true;
    error.value = "";
    try {
        const data = await listResources(month.value);
        summary.value = data.summary;
        people.value = data.items;
    } catch (err) {
        error.value = err instanceof Error ? err.message : "加载失败";
    } finally {
        loading.value = false;
    }
}

async function openTasks(person: ResourcePerson): Promise<void> {
    current.value = person;
    modal.value = "tasks";
    modalError.value = "";
    tasks.value = [];
    tasksLoading.value = true;
    try {
        const data = await listPersonTasks(person.id);
        tasks.value = data.items;
    } catch (err) {
        modalError.value = err instanceof Error ? err.message : "读取任务失败";
    } finally {
        tasksLoading.value = false;
    }
}

async function openCalendar(person: ResourcePerson): Promise<void> {
    current.value = person;
    modal.value = "calendar";
    modalError.value = "";
    tasks.value = [];
    tasksLoading.value = true;
    try {
        const data = await getPersonCalendar(person.id);
        tasks.value = data.items;
    } catch (err) {
        modalError.value = err instanceof Error ? err.message : "读取日历失败";
    } finally {
        tasksLoading.value = false;
    }
}

function openTask(task: { id: string }): void {
    modal.value = "";
    void router.push(`/tasks/${task.id}`);
}

onMounted(() => {
    void load();
});
</script>

<template>
    <section class="mx-auto max-w-[1180px]">
        <header class="flex flex-wrap items-end justify-between gap-3">
            <div>
                <h1 class="font-display text-[26px] leading-tight tracking-tight text-ink">资源视图</h1>
                <p class="mt-1 text-[11.5px] text-ink-faint">人员投入 / 在办任务 / 完成率与饱和度</p>
            </div>
            <button class="btn-quiet !py-1.5 text-[12px]" type="button" @click="load">刷新</button>
        </header>

        <p v-if="error" class="mt-3 border border-accent/30 bg-accent-soft/60 px-4 py-2 text-[12px] text-accent">{{ error }}</p>

        <div class="mt-4 grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
            <div class="shell-card px-4 py-3">
                <p class="text-[11px] text-ink-faint">可见人员</p>
                <p class="mt-1 font-display text-[26px] leading-none text-ink">{{ summary.people }}</p>
            </div>
            <div class="shell-card px-4 py-3">
                <p class="text-[11px] text-ink-faint">项目参与关系</p>
                <p class="mt-1 font-display text-[26px] leading-none text-ink">{{ summary.assignments }}</p>
            </div>
            <div class="shell-card px-4 py-3">
                <p class="text-[11px] text-ink-faint">在办任务</p>
                <p class="mt-1 font-display text-[26px] leading-none text-ink">{{ summary.open_tasks }}</p>
            </div>
            <div class="shell-card px-4 py-3">
                <p class="text-[11px] text-ink-faint">逾期任务</p>
                <p class="mt-1 font-display text-[26px] leading-none" :class="summary.overdue ? 'text-accent' : 'text-ink'">
                    {{ summary.overdue }}
                </p>
            </div>
        </div>

        <div class="mt-4 flex items-baseline gap-2">
            <p class="text-[10.5px] font-medium tracking-[0.08em] text-ink-faint uppercase">考核</p>
            <span class="text-[11px] text-ink-faint">{{ summary.month }}</span>
        </div>
        <div class="mt-2 grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
            <div class="shell-card px-4 py-3">
                <p class="text-[11px] text-ink-faint">平均完成率</p>
                <p class="mt-1 font-display text-[26px] leading-none text-ink">
                    {{ summary.avg_completion === null ? "—" : `${summary.avg_completion}%` }}
                </p>
                <p class="mt-1 text-[10.5px] text-ink-faint">基于 {{ summary.completion_people }} 人</p>
            </div>
            <div class="shell-card px-4 py-3">
                <p class="text-[11px] text-ink-faint">平均饱和度</p>
                <p class="mt-1 font-display text-[26px] leading-none text-ink">{{ summary.avg_saturation }}%</p>
                <p class="mt-1 text-[10.5px] text-ink-faint">含 0 工时 {{ summary.zero_hours }} 人</p>
            </div>
            <div class="shell-card px-4 py-3">
                <p class="text-[11px] text-ink-faint">超载人员（&gt;100%）</p>
                <p class="mt-1 font-display text-[26px] leading-none" :class="summary.overload ? 'text-accent' : 'text-ink'">
                    {{ summary.overload }}
                </p>
                <p class="mt-1 text-[10.5px] text-ink-faint">饱和度超过 100%</p>
            </div>
            <div class="shell-card px-4 py-3">
                <p class="text-[11px] text-ink-faint">低负荷人员（&lt;50%）</p>
                <p class="mt-1 font-display text-[26px] leading-none" :class="summary.low_load ? 'text-amber-700' : 'text-ink'">
                    {{ summary.low_load }}
                </p>
                <p class="mt-1 text-[10.5px] text-ink-faint">含 0% 工时人员</p>
            </div>
        </div>

        <div class="mt-4 shell-card px-4 py-3">
            <div class="flex flex-wrap items-center gap-5">
                <label class="flex items-center gap-2 text-[12px] text-ink-soft">
                    <span class="shrink-0">姓名</span>
                    <input v-model="keyword" class="field !w-[200px] !py-1.5 !text-[12.5px]" placeholder="输入姓名搜索" type="text" />
                </label>
                <label class="flex items-center gap-2 text-[12px] text-ink-soft">
                    <span class="shrink-0">考核月份</span>
                    <input v-model="month" class="field !w-[150px] !py-1.5 !text-[12.5px]" type="month" @change="onMonthChange" />
                </label>
                <span v-if="summary.workdays" class="text-[11px] text-ink-faint">
                    {{ summary.workdays }} 个工作日 · 标准工时 {{ summary.standard_hours }} h
                </span>
            </div>
        </div>

        <div class="mt-4 shell-card">
            <div v-if="loading" class="px-5 py-16 text-center text-[12.5px] text-ink-faint">正在加载…</div>
            <div v-else-if="!filtered.length" class="px-5 py-16 text-center text-[12.5px] text-ink-faint">没有匹配的人员</div>
            <div v-else class="overflow-x-auto">
                <table class="w-full min-w-[1120px] text-[12px]">
                    <thead class="border-b border-line bg-white text-left text-[10.5px] tracking-[0.06em] text-ink-faint uppercase">
                        <tr>
                            <th class="whitespace-nowrap px-4 py-2 font-medium">姓名</th>
                            <th class="whitespace-nowrap px-4 py-2 font-medium">岗位 / 头衔</th>
                            <th class="whitespace-nowrap px-4 py-2 font-medium">项目任务</th>
                            <th class="whitespace-nowrap px-4 py-2 font-medium">日常任务</th>
                            <th class="whitespace-nowrap px-4 py-2 font-medium">完成率</th>
                            <th class="whitespace-nowrap px-4 py-2 font-medium">饱和度</th>
                            <th class="whitespace-nowrap px-4 py-2 font-medium">截止释放日</th>
                            <th class="whitespace-nowrap px-4 py-2 font-medium">明细</th>
                            <th class="whitespace-nowrap px-4 py-2 font-medium">日历</th>
                        </tr>
                    </thead>
                    <tbody class="divide-y divide-line">
                        <tr v-for="p in filtered" :key="p.id" class="bg-white hover:bg-paper">
                            <td class="whitespace-nowrap px-4 py-2 text-ink"><b>{{ p.name }}</b></td>
                            <td class="whitespace-nowrap px-4 py-2 text-ink-soft">{{ p.job_type }}<template v-if="p.title"> · {{ p.title }}</template></td>
                            <td class="whitespace-nowrap px-4 py-2">
                                <span
                                    class="inline-block min-w-[26px] border px-1.5 py-0.5 text-center text-[11px]"
                                    :class="p.project_open ? 'border-line bg-paper text-ink' : 'border-line bg-white text-ink-faint'"
                                >{{ p.project_open }}</span>
                            </td>
                            <td class="whitespace-nowrap px-4 py-2">
                                <span
                                    class="inline-block min-w-[26px] border px-1.5 py-0.5 text-center text-[11px]"
                                    :class="p.daily_open ? 'border-line bg-paper text-ink' : 'border-line bg-white text-ink-faint'"
                                >{{ p.daily_open }}</span>
                            </td>
                            <td
                                class="whitespace-nowrap px-4 py-2"
                                :title="p.completed_tasks ? `按时 ${p.on_time_tasks} / 完成 ${p.completed_tasks}` : '当月无完成的任务'"
                            >
                                <span class="text-[12px] font-medium" :class="completionClass(p.completion_rate)">
                                    {{ p.completion_rate === null ? "—" : `${p.completion_rate}%` }}
                                </span>
                            </td>
                            <td class="whitespace-nowrap px-4 py-2">
                                <span class="text-[12px] font-medium" :class="saturationClass(p.saturation)">{{ p.saturation }}%</span>
                            </td>
                            <td class="whitespace-nowrap px-4 py-2 text-ink-soft">{{ fmtDay(p.release_date) }}</td>
                            <td class="whitespace-nowrap px-4 py-2">
                                <button class="btn-ghost !px-2 !py-0.5 text-[11px]" type="button" @click="openTasks(p)">查看</button>
                            </td>
                            <td class="whitespace-nowrap px-4 py-2">
                                <button class="btn-ghost !px-2 !py-0.5 text-[11px]" type="button" @click="openCalendar(p)">日历</button>
                            </td>
                        </tr>
                    </tbody>
                </table>
            </div>
        </div>

        <Modal :open="modal === 'tasks'" :title="`${current?.name || ''} · 在办任务`" width="960px" @close="modal = ''">
            <p v-if="modalError" class="mb-3 border border-accent/30 bg-accent-soft/60 px-3 py-2 text-[12px] text-accent">{{ modalError }}</p>
            <div v-if="tasksLoading" class="py-10 text-center text-[12.5px] text-ink-faint">正在加载…</div>
            <div v-else-if="!tasks.length" class="py-10 text-center text-[12.5px] text-ink-faint">当前没有在办任务</div>
            <div v-else class="overflow-x-auto">
                <table class="w-full min-w-[820px] table-fixed text-[12px]">
                    <colgroup>
                        <col style="width: 30%" />
                        <col style="width: 16%" />
                        <col style="width: 14%" />
                        <col style="width: 16%" />
                        <col style="width: 24%" />
                    </colgroup>
                    <thead class="border-b border-line text-left text-[10.5px] text-ink-faint">
                        <tr>
                            <th class="px-2 py-2 font-medium">任务</th>
                            <th class="px-2 py-2 font-medium">项目</th>
                            <th class="whitespace-nowrap px-2 py-2 font-medium">类型</th>
                            <th class="whitespace-nowrap px-2 py-2 font-medium">状态</th>
                            <th class="whitespace-nowrap px-2 py-2 font-medium">计划起止</th>
                        </tr>
                    </thead>
                    <tbody class="divide-y divide-line">
                        <tr v-for="t in tasks" :key="t.id" class="cursor-pointer hover:bg-paper" @click="openTask(t)">
                            <td class="px-2 py-2 text-ink">
                                <span class="line-clamp-2">{{ t.title }}</span>
                            </td>
                            <td class="max-w-[180px] truncate px-2 py-2 text-ink-soft" :title="t.project_name">{{ t.project_name }}</td>
                            <td class="whitespace-nowrap px-2 py-2 text-ink-soft">{{ t.daily ? "日常任务" : t.task_type || "项目任务" }}</td>
                            <td class="whitespace-nowrap px-2 py-2">
                                <span class="text-ink-soft">{{ t.status }}</span>
                                <span
                                    v-if="t.overdue"
                                    class="ml-1 border border-accent/40 bg-accent-soft px-1 py-0.5 text-[10px] text-accent"
                                >逾期</span>
                            </td>
                            <td class="whitespace-nowrap px-2 py-2 text-ink-faint">{{ fmtDay(t.plan_start) }} ~ {{ fmtDay(t.plan_due) }}</td>
                        </tr>
                    </tbody>
                </table>
            </div>
        </Modal>

        <Modal :open="modal === 'calendar'" :title="`${current?.name || ''} · 资源日历`" width="1040px" @close="modal = ''">
            <p v-if="modalError" class="mb-3 border border-accent/30 bg-accent-soft/60 px-3 py-2 text-[12px] text-accent">{{ modalError }}</p>
            <div v-if="tasksLoading" class="py-10 text-center text-[12.5px] text-ink-faint">正在加载…</div>
            <ResourceCalendar v-else :tasks="tasks" @select-task="openTask" />
        </Modal>

        <Modal :open="modal === 'help'" title="资源视图 · 统计口径" width="720px" @close="modal = ''">
            <div class="space-y-4 text-[12px] leading-6 text-ink-soft">
                <section>
                    <h4 class="text-[12.5px] font-medium text-ink">数据范围</h4>
                    <ul class="mt-1 list-disc space-y-1 pl-4">
                        <li>部门经理：研发部全体 + 全部在职项目经理，统计这些人在全部项目上的数据。</li>
                        <li>项目经理：自己担任项目经理的项目里、参与中的研发部成员，不含自己；只统计自己项目里的任务和工时。</li>
                    </ul>
                </section>
                <section>
                    <h4 class="text-[12.5px] font-medium text-ink">列表与当前负荷</h4>
                    <ul class="mt-1 list-disc space-y-1 pl-4">
                        <li>在办任务：状态为「未开始 / 进行中 / 已延期」的任务。</li>
                        <li>项目任务 / 日常任务：按任务类型的组别区分，组别为「日常任务」的计入日常任务，其余计入项目任务。</li>
                        <li>逾期任务：在办任务中，计划完成日早于今天的任务；当天到期不算逾期。</li>
                        <li>截止释放日：该人所有在办任务中计划完成日的最大值；没有在办任务时显示「—」。</li>
                    </ul>
                </section>
                <section>
                    <h4 class="text-[12.5px] font-medium text-ink">完成率（考核月份）</h4>
                    <p class="mt-1">
                        完成率 = 当月完成且「实际完成日 ≤ 计划完成日」的任务数 ÷ 当月完成的、有计划完成日的任务数 × 100%。
                    </p>
                    <p class="mt-1">仅统计所选月份内实际完成的任务；没有可统计任务时显示「—」，不计入平均完成率。</p>
                </section>
                <section>
                    <h4 class="text-[12.5px] font-medium text-ink">饱和度（考核月份）</h4>
                    <p class="mt-1">
                        饱和度 = 当月工时明细合计 ÷（当月工作日 × 8 小时）× 100%。
                    </p>
                    <p class="mt-1">工作日暂按周一至周五计算，不含法定节假日；当月没有工时时为 0%。</p>
                </section>
                <section>
                    <h4 class="text-[12.5px] font-medium text-ink">四张考核卡片</h4>
                    <ul class="mt-1 list-disc space-y-1 pl-4">
                        <li>平均完成率：只对当月有完成任务的人求平均，副标题显示参与平均的人数。</li>
                        <li>平均饱和度：对全部可见人员求平均，0 工时也计入，副标题显示 0 工时人数。</li>
                        <li>超载人员：饱和度大于 100% 的人数。</li>
                        <li>低负荷人员：饱和度小于 50% 的人数，0% 也算低负荷。</li>
                    </ul>
                </section>
                <section>
                    <h4 class="text-[12.5px] font-medium text-ink">日历</h4>
                    <p class="mt-1">
                        按任务计划起止区间涂色：有任务的日期浅橙，周末浅灰，逾期任务左侧红条，今天只高亮日期数字。
                        相邻月份的日期只显示灰色日期号，不显示任务。
                    </p>
                </section>
            </div>
        </Modal>

        <button
            class="fixed bottom-6 right-6 z-40 flex h-10 w-10 items-center justify-center rounded-full border border-line bg-white font-display text-[18px] text-ink-soft shadow-[0_8px_24px_rgba(18,19,22,0.14)] transition hover:border-ink/30 hover:text-ink"
            type="button"
            title="统计口径说明"
            aria-label="统计口径说明"
            @click="modal = 'help'"
        >?</button>
    </section>
</template>
