<script setup lang="ts">
/** 系统管理：人员、智能体中心（身份/流程/事件/提议）与任务类型。 */
import { RouterLink, RouterView, useRoute } from "vue-router";

const route = useRoute();

const tabs = [
    { label: "人员管理", to: "/admin/users" },
    { label: "智能体中心", to: "/admin/agents" },
    { label: "任务类型", to: "/admin/task-types" },
];

function active(to: string): boolean {
    return route.path.startsWith(to);
}
</script>

<template>
    <div class="mx-auto max-w-[1180px]">
        <div class="flex items-center gap-1 border-b border-line">
            <RouterLink
                v-for="t in tabs"
                :key="t.to"
                :to="t.to"
                class="px-3 py-2 text-[12.5px] transition-colors"
                :class="active(t.to) ? 'border-b-2 border-accent text-ink' : 'text-ink-soft hover:text-ink'"
            >
                {{ t.label }}
            </RouterLink>
        </div>
        <div class="mt-5">
            <RouterView />
        </div>
    </div>
</template>
