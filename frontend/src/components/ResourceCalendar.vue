<script setup lang="ts">
/** 资源日历：按任务计划起止区间涂色，格内显示当天任务。 */
import { computed } from "vue";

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
        /** 起始日 YYYY-MM-DD，默认今天 */
        startDate?: string;
        days?: number;
        showLegend?: boolean;
    }>(),
    { days: 14, showLegend: true },
);

const emit = defineEmits<{ (e: "select-task", task: CalendarTask): void }>();

const WEEKDAYS = ["日", "一", "二", "三", "四", "五", "六"];

function iso(d: Date): string {
    const pad = (n: number) => String(n).padStart(2, "0");
    return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`;
}

function dateOf(value?: string | null): string {
    return value ? String(value).slice(0, 10) : "";
}

const todayIso = iso(new Date());

const dayList = computed(() => {
    const base = props.startDate ? new Date(`${props.startDate}T00:00:00`) : new Date();
    base.setHours(0, 0, 0, 0);
    return Array.from({ length: props.days }, (_, i) => {
        const d = new Date(base);
        d.setDate(d.getDate() + i);
        const day = iso(d);
        const wd = d.getDay();
        return {
            iso: day,
            label: day.slice(5),
            weekday: `周${WEEKDAYS[wd]}`,
            weekend: wd === 0 || wd === 6,
            today: day === todayIso,
        };
    });
});

/** 任务覆盖的日期（只有一侧日期时按单日处理）。 */
function spanOf(task: CalendarTask): { start: string; end: string } {
    const start = dateOf(task.plan_start) || dateOf(task.plan_due);
    const end = dateOf(task.plan_due) || dateOf(task.plan_start);
    return { start, end };
}

const tasksByDay = computed(() => {
    const map = new Map<string, CalendarTask[]>();
    for (const day of dayList.value) {
        const items = props.tasks.filter((t) => {
            const { start, end } = spanOf(t);
            return Boolean(start && end && day.iso >= start && day.iso <= end);
        });
        map.set(day.iso, items);
    }
    return map;
});

function dayTasks(day: string): CalendarTask[] {
    return tasksByDay.value.get(day) ?? [];
}
</script>

<template>
    <div>
        <div class="overflow-x-auto">
            <div class="min-w-[860px] border border-line">
                <div
                    class="grid border-b border-line bg-paper text-center text-[10.5px] text-ink-faint"
                    :style="{ gridTemplateColumns: `repeat(${days}, minmax(0, 1fr))` }"
                >
                    <div
                        v-for="d in dayList"
                        :key="d.iso"
                        class="border-r border-line px-1 py-1.5 last:border-r-0"
                        :class="{ 'bg-paper-deep': d.weekend, 'text-accent': d.today }"
                    >
                        <div class="font-mono text-[11px]">{{ d.label }}</div>
                        <div>{{ d.weekday }}</div>
                    </div>
                </div>
                <div
                    class="grid"
                    :style="{ gridTemplateColumns: `repeat(${days}, minmax(0, 1fr))` }"
                >
                    <div
                        v-for="d in dayList"
                        :key="d.iso"
                        class="min-h-[112px] border-r border-line p-1 align-top last:border-r-0"
                        :class="{
                            'bg-paper/60': d.weekend && !dayTasks(d.iso).length,
                            'bg-accent-soft/60': dayTasks(d.iso).length > 0,
                        }"
                    >
                        <div
                            v-for="t in dayTasks(d.iso).slice(0, 3)"
                            :key="t.id"
                            class="mb-1 cursor-pointer border-l-2 pl-1 text-[10.5px] leading-[1.25]"
                            :class="t.overdue ? 'border-accent text-accent' : 'border-ink/25 text-ink-soft'"
                            :title="`${t.title}${t.project_name ? ` · ${t.project_name}` : ''}`"
                            @click="emit('select-task', t)"
                        >
                            <span class="line-clamp-2 break-all">{{ t.title }}</span>
                        </div>
                        <div v-if="dayTasks(d.iso).length > 3" class="pl-1 text-[10px] text-ink-faint">
                            +{{ dayTasks(d.iso).length - 3 }} 项
                        </div>
                    </div>
                </div>
            </div>
        </div>

        <div v-if="showLegend" class="mt-2 flex flex-wrap items-center gap-4 text-[10.5px] text-ink-faint">
            <span class="flex items-center gap-1.5">
                <span class="inline-block h-2.5 w-2.5 bg-accent-soft"></span>有任务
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
