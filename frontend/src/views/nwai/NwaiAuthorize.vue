<script setup lang="ts">
/** nwai 授权页：已登录用户确认是否允许本机 CLI 以本人身份接入。 */
import { computed, onMounted, ref } from "vue";
import { useRoute } from "vue-router";

import { confirmNwaiAuthorize, getNwaiAuthorizeInfo, type NwaiAuthorizeInfo } from "@/@api/nwai";

const route = useRoute();
const loading = ref(true);
const saving = ref(false);
const error = ref("");
const info = ref<NwaiAuthorizeInfo | null>(null);

const params = computed(() => ({
    state: String(route.query.state ?? ""),
    code_challenge: String(route.query.code_challenge ?? ""),
    redirect_uri: String(route.query.redirect_uri ?? ""),
    device: String(route.query.device ?? ""),
}));

async function load(): Promise<void> {
    loading.value = true;
    error.value = "";
    if (!params.value.state || !params.value.code_challenge || !params.value.redirect_uri) {
        loading.value = false;
        error.value = "授权参数缺失，请回到终端重新执行 nwai login";
        return;
    }
    try {
        info.value = await getNwaiAuthorizeInfo(params.value);
    } catch (err) {
        error.value = err instanceof Error ? err.message : "读取授权信息失败";
    } finally {
        loading.value = false;
    }
}

async function decide(approve: boolean): Promise<void> {
    if (saving.value) return;
    saving.value = true;
    error.value = "";
    try {
        const result = await confirmNwaiAuthorize({ ...params.value, approve });
        window.location.href = result.redirect;
    } catch (err) {
        error.value = err instanceof Error ? err.message : "授权失败";
        saving.value = false;
    }
}

onMounted(load);
</script>

<template>
    <div class="flex min-h-[60vh] items-center justify-center px-4">
        <div class="shell-card w-full max-w-[520px] px-6 py-6">
            <h1 class="font-display text-[18px] text-ink">允许 nwai 接入？</h1>
            <p class="mt-2 text-[12.5px] leading-6 text-ink-soft">
                本机命令行工具 nwai 请求以
                <strong class="text-ink">{{ info?.user?.name || "当前账号" }}</strong>
                的身份访问研发工作台。
            </p>

            <div v-if="loading" class="mt-4 text-[12px] text-ink-faint">正在读取授权信息…</div>

            <template v-else-if="info">
                <dl class="mt-3 space-y-1 rounded-lg border border-line bg-white px-3 py-2 text-[12px]">
                    <div class="flex gap-2">
                        <dt class="w-20 shrink-0 text-ink-faint">设备</dt>
                        <dd class="min-w-0 flex-1 truncate text-ink-soft">{{ info.device || "未命名设备" }}</dd>
                    </div>
                    <div class="flex gap-2">
                        <dt class="w-20 shrink-0 text-ink-faint">账号</dt>
                        <dd class="min-w-0 flex-1 truncate text-ink-soft">{{ info.user?.name }}</dd>
                    </div>
                    <div class="flex gap-2">
                        <dt class="w-20 shrink-0 text-ink-faint">部门</dt>
                        <dd class="min-w-0 flex-1 truncate text-ink-soft">{{ info.user?.dept || "-" }}</dd>
                    </div>
                </dl>
                <p class="mt-3 rounded-md border border-amber-200 bg-amber-50 px-3 py-2 text-[11.5px] leading-5 text-amber-800">
                    授权后，该设备可以以你的身份查看和操作你名下的任务。设备令牌可以在账号页单独吊销。
                </p>
                <p v-if="error" class="mt-3 rounded-md border border-danger/30 bg-danger-soft/60 px-3 py-2 text-[12px] text-danger">
                    {{ error }}
                </p>
                <div class="mt-5 flex justify-end gap-2">
                    <button class="btn-quiet" type="button" :disabled="saving" @click="decide(false)">拒绝</button>
                    <button class="btn-solid" type="button" :disabled="saving" @click="decide(true)">
                        {{ saving ? "处理中…" : "允许接入" }}
                    </button>
                </div>
            </template>

            <template v-else>
                <p class="mt-4 rounded-md border border-danger/30 bg-danger-soft/60 px-3 py-2 text-[12px] text-danger">
                    {{ error || "授权参数无效" }}
                </p>
            </template>
        </div>
    </div>
</template>
