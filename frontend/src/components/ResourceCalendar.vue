<script setup lang="ts">
/** 资源日历：标准月历，按任务计划起止区间涂色，格内显示当天任务。 */
import { computed, ref } from "vue";

export interface CalendarTask {
    id: string;
    title: string;
    status?: string;
    plan_start?: string | null;
    plan_due?: string | null;
    overdue?: boolean;
    project_name?: string;
}

const props = withDefaults(
    defineProps<{
        tasks: CalendarTask[];
        /** 初始月份 YYYY-MM，默认当前月 */
        initialMonth?: string;
        showLegend?: boolean;
    }>(),
    { showLegend: true },
);

const emit = defineEmits<{
    (e: "select-task", task: CalendarTask): void;
    (e: "month-change", month: string): void;
}>();

const WEEKDAYS = ["一", "二", "三", "四", "五", "六", "日"];

function iso(d: Date): string {
    const pad = (n: number) => String(n).padStart(2, "0");
    return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`;
}

function dateOf(value?: string | null): string {
    return value ? String(value).slice(0, 10) : "";
}

function monthStart(value?: string): Date {
    if (value && /^\d{4}-\d{2}$/.test(value)) {
        const [y, m] = value.split("-").map(Number);
        return new Date(y, m - 1, 1);
    }
    const now = new Date();
    return new Date(now.getFullYear(), now.getMonth(), 1);
}

const todayIso = iso(new Date());
const cursor = ref(monthStart(props.initialMonth));

const monthLabel = computed(() => `${cursor.value.getFullYear()}年${cursor.value.getMonth() + 1}月`);

const weeks = computed(() => {
    const year = cursor.value.getFullYear();
    const month = cursor.value.getMonth();
    const firstOffset = (new Date(year, month, 1).getDay() + 6) % 7; // 周一为第一列
    const daysInMonth = new Date(year, month + 1, 0).getDate();
    const total = Math.ceil((firstOffset + daysInMonth) / 7) * 7;

    const cells = Array.from({ length: total }, (_, i) => {
        const dayNumber = i - firstOffset + 1;
        const date = new Date(year, month, dayNumber);
        const weekday = date.getDay();
        return {
            iso: iso(date),
            day: date.getDate(),
            inMonth: dayNumber >= 1 && dayNumber <= daysInMonth,
            weekend: weekday === 0 || weekday === 6,
            today: iso(date) === todayIso,
        };
    });

    const rows: (typeof cells)[] = [];
    for (let i = 0; i < cells.length; i += 7) rows.push(cells.slice(i, i + 7));
    return rows;
});

function spanOf(task: CalendarTask): { start: string; end: string } {
    const start = dateOf(task.plan_start) || dateOf(task.plan_due);
    const end = dateOf(task.plan_due) || dateOf(task.plan_start);
    return { start, end };
}

const tasksByDay = computed(() => {
    const map = new Map<string, CalendarTask[]>();
    for (const task of props.tasks) {
        const { start, end } = spanOf(task);
        if (!start || !end) continue;
        const cursorDate = new Date(`${start}T00:00:00`);
        const endDate = new Date(`${end}T00:00:00`);
        for (let d = new Date(cursorDate); d <= endDate; d.setDate(d.getDate() + 1)) {
            const key = iso(d);
            const list = map.get(key);
            if (list) list.push(task);
            else map.set(key, [task]);
        }
    }
    return map;
});

function dayTasks(day: string): CalendarTask[] {
    return tasksByDay.value.get(day) ?? [];
}

function shiftMonth(delta: number): void {
    cursor.value = new Date(cursor.value.getFullYear(), cursor.value.getMonth() + delta, 1);
    emit("month-change", `${cursor.value.getFullYear()}-${String(cursor.value.getMonth() + 1).padStart(2, "0")}`);
}

function goToday(): void {
    cursor.value = monthStart();
    emit("month-change", `${cursor.value.getFullYear()}-${String(cursor.value.getMonth() + 1).padStart(2, "0")}`);
}
</script>

<template>
    <div>
        <div class="mb-2 flex items-center justify-between">
            <div class="flex items-center gap-1">
                <button class="btn-ghost !px-2 !py-1 text-[13px]" type="button" title="上个月" @click="shiftMonth(-1)">‹</button>
                <span class="min-w-[92px] text-center font-display text-[14px] text-ink">{{ monthLabel }}</span>
                <button class="btn-ghost !px-2 !py-1 text-[13px]" type="button" title="下个月" @click="shiftMonth(1)">›</button>
            </div>
            <button class="btn-quiet !px-2 !py-1 text-[11.5px]" type="button" @click="goToday">今天</button>
        </div>

        <div class="overflow-x-auto">
            <div class="min-w-[720px] border border-line">
                <div class="grid grid-cols-7 border-b border-line bg-paper text-center text-[10.5px] text-ink-faint">
                    <div v-for="w in WEEKDAYS" :key="w" class="border-r border-line py-1.5 last:border-r-0">周{{ w }}</div>
                </div>
                <div
                    v-for="(week, wi) in weeks"
                    :key="wi"
                    class="grid grid-cols-7"
                    :class="{ 'border-t border-line': wi > 0 }"
                >
                    <div
                        v-for="d in week"
                        :key="d.iso"
                        class="min-h-[96px] border-r border-line p-1 last:border-r-0"
                        :class="{
                            'bg-emerald-50': d.inMonth && d.today,
                            'bg-paper/40 text-ink-faint': !d.inMonth,
                            'bg-paper/60': d.inMonth && !d.today && d.weekend && !dayTasks(d.iso).length,
                            'bg-accent-soft/60': d.inMonth && !d.today && dayTasks(d.iso).length > 0,
                        }"
                    >
                        <div class="mb-0.5 flex items-center justify-between">
                            <span
                                class="inline-flex h-5 min-w-5 items-center justify-center px-1 text-[11px]"
                                :class="{
                                    'font-medium text-ink': d.inMonth && !d.today,
                                    'text-ink-faint': !d.inMonth,
                                    'bg-emerald-600 text-white': d.today,
                                }"
                            >{{ d.day }}</span>
                        </div>
                        <template v-if="d.inMonth">
                            <div
                                v-for="t in dayTasks(d.iso).slice(0, 3)"
                                :key="t.id"
                                class="mb-0.5 cursor-pointer border-l-2 pl-1 text-[10.5px] leading-[1.25]"
                                :class="t.overdue ? 'border-accent text-accent' : 'border-ink/25 text-ink-soft'"
                                :title="`${t.title}${t.project_name ? ` · ${t.project_name}` : ''}`"
                                @click="emit('select-task', t)"
                            >
                                <span class="line-clamp-2 break-all">{{ t.title }}</span>
                            </div>
                            <div v-if="dayTasks(d.iso).length > 3" class="pl-1 text-[10px] text-ink-faint">
                                +{{ dayTasks(d.iso).length - 3 }} 项
                            </div>
                        </template>
                    </div>
                </div>
            </div>
        </div>

        <div v-if="showLegend" class="mt-2 flex flex-wrap items-center gap-4 text-[10.5px] text-ink-faint">
            <span class="flex items-center gap-1.5">
                <span class="inline-block h-2.5 w-2.5 bg-accent-soft"></span>有任务
            </span>
            <span class="flex items-center gap-1.5">
                <span class="inline-block h-2.5 w-2.5 bg-emerald-600"></span>今天
            </span>
            <span class="flex items-center gap-1.5">
                <span class="inline-block h-2.5 w-2.5 border border-line bg-white"></span>空闲
            </span>
            <span class="flex items-center gap-1.5">
                <span class="inline-block h-2.5 w-2.5 bg-paper-deep"></span>周末
            </span>
            <span class="flex items-center gap-1.5">
                <span class="inline-block h-2.5 w-0.5 bg-accent"></span>逾期任务
            </span>
        </div>
    </div>
</template>
