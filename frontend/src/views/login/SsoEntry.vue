<script setup lang="ts">
/** 总体工作台正向 SSO 入口。调用时机：从总体点「打开工作台」跳转 /sso-entry?ticket=...。 */
import { onMounted, ref } from "vue";
import { useRoute, useRouter } from "vue-router";

import { exchangeSSOTicket } from "@/@api/oa";
import { request } from "@/@api/http";
import { useAuth } from "@/store/auth";

const route = useRoute();
const router = useRouter();
const auth = useAuth();

const status = ref<"checking" | "error">("checking");
const message = ref("");
const oaBaseUrl = ref("https://workbench.nwbd.net");
let started = false;

interface AuthConfig {
    oaBaseUrl?: string;
    oaEnabled?: boolean;
}

async function loadOAConfig(): Promise<void> {
    try {
        const cfg = await request<AuthConfig>("/api/auth/config");
        if (cfg.oaBaseUrl) oaBaseUrl.value = cfg.oaBaseUrl;
    } catch {
        // 使用默认总体基址
    }
}

function fail(text: string): void {
    status.value = "error";
    message.value = text || "免登失败，请回到总体工作台重新打开";
}

onMounted(async () => {
    if (started) return;
    started = true;
    const rawTicket = route.query.ticket;
    const ticket = typeof rawTicket === "string" ? rawTicket.trim() : "";
    // 立即从地址栏移除 ticket，避免票据留在历史记录/地址栏
    if (rawTicket !== undefined) {
        void router.replace({ path: "/sso-entry", query: {} });
    }
    void loadOAConfig();
    if (!ticket) {
        fail("缺少免登票据，请回到总体工作台重新打开。");
        return;
    }
    try {
        // 不缓存票据、不自动重试、不写入 localStorage（仅正式 token 由 setSession 保存）
        const result = await exchangeSSOTicket(ticket);
        auth.setSession(result.user, result.token);
        await router.replace("/");
    } catch (err) {
        fail(err instanceof Error ? err.message : "免登失败，请回到总体工作台重新打开");
    }
});
</script>

<template>
    <div class="flex min-h-screen items-center justify-center bg-paper px-6">
        <div class="w-full max-w-[440px] rounded-xl border border-line bg-white p-7 shadow-[0_12px_32px_rgba(18,49,78,0.08)]">
            <div class="flex items-center gap-2.5">
                <span class="flex h-8 w-8 items-center justify-center rounded-lg bg-gradient-to-br from-[#2e7cd6] to-[#5aa3ee] text-[15px] font-semibold text-white">N</span>
                <span class="text-[14px] font-medium text-ink">诺维研发工作台</span>
            </div>

            <template v-if="status === 'checking'">
                <h1 class="mt-6 font-display text-[20px] text-ink">正在进入工作台…</h1>
                <p class="mt-2 text-[12px] leading-relaxed text-ink-faint">正在校验总体免登票据，请稍候。</p>
            </template>

            <template v-else>
                <h1 class="mt-6 font-display text-[20px] text-ink">无法进入工作台</h1>
                <p class="mt-3 rounded-md border border-danger/25 bg-danger-soft/50 px-3 py-2 text-[12px] leading-relaxed text-danger">
                    {{ message }}
                </p>
                <p class="mt-3 text-[11.5px] leading-relaxed text-ink-faint">
                    免登票据 30 秒内有效且只能使用一次；本页不会自动重试或自动跳回总体。
                </p>
                <a
                    class="btn-solid mt-5 inline-flex w-full items-center justify-center py-2.5 text-[12.5px]"
                    :href="oaBaseUrl"
                >
                    回总体重新打开工作台
                </a>
            </template>
        </div>
    </div>
</template>
