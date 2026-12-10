<script setup lang="ts">
/** 技能输入弹窗：上传文件 + 备注，保存并继续执行。 */
import { computed, ref, watch } from "vue";

import { reworkTask, skillInputFileURL, submitSkillInput, type SkillInputRequest } from "@/@api/tasks";

const props = defineProps<{
    taskId: string;
    request: SkillInputRequest | null;
    /** input = 补充输入；rework = 退回返工 */
    mode?: "input" | "rework";
}>();

const emit = defineEmits<{
    (e: "close"): void;
    (e: "submitted"): void;
}>();

const files = ref<File[]>([]);
const note = ref("");
const submitting = ref(false);
const error = ref("");
const fileInput = ref<HTMLInputElement | null>(null);

watch(
    () => props.request,
    (req) => {
        files.value = [];
        note.value = req?.note ?? "";
        error.value = "";
    },
    { immediate: true },
);

const existingFiles = computed(() => (props.request?.files ?? []).filter((f) => !f.deleted));
const isRework = computed(() => props.mode === "rework");
const canSubmit = computed(() => {
    if (isRework.value) return note.value.trim() !== "";
    return Boolean(props.request) && (files.value.length > 0 || note.value.trim() !== "");
});

function pickFiles(event: Event): void {
    const input = event.target as HTMLInputElement;
    files.value = Array.from(input.files ?? []);
}

function removeFile(index: number): void {
    files.value.splice(index, 1);
    if (fileInput.value) fileInput.value.value = "";
}

async function submit(): Promise<void> {
    if (!canSubmit.value || submitting.value) return;
    if (!isRework.value && !props.request) return;
    submitting.value = true;
    error.value = "";
    try {
        if (isRework.value) {
            await reworkTask(props.taskId, note.value.trim(), files.value);
        } else if (props.request) {
            await submitSkillInput(props.taskId, props.request.id, note.value.trim(), files.value);
        }
        emit("submitted");
    } catch (err) {
        error.value = err instanceof Error ? err.message : "提交失败";
    } finally {
        submitting.value = false;
    }
}
</script>

<template>
    <div class="fixed inset-0 z-40 flex items-center justify-center bg-navy/40 px-4" @click.self="emit('close')">
        <div class="w-full max-w-[560px] rounded-xl border border-line bg-white shadow-[0_24px_64px_rgba(18,49,78,0.24)]">
            <header class="flex items-start justify-between border-b border-line px-5 py-3.5">
                <div>
                    <h3 class="font-display text-[15px] text-ink">{{ isRework ? "退回返工" : "补充技能输入" }}</h3>
                    <p class="mt-0.5 text-[11px] text-ink-faint">
                        {{ isRework
                            ? "指出这版的问题和希望怎么改；提交后任务会重新执行，可附参考文件"
                            : (request?.message || "上传技能需要的文件，补充后继续执行") }}
                    </p>
                </div>
                <button class="text-[18px] leading-none text-ink-faint hover:text-ink" type="button" @click="emit('close')">×</button>
            </header>

            <div class="px-5 py-4">
                <div v-if="!isRework && existingFiles.length" class="rounded-lg mb-3 border border-line bg-paper px-3 py-2">
                    <p class="text-[10.5px] tracking-[0.08em] text-ink-faint uppercase">已提交文件</p>
                    <ul class="mt-1 space-y-1">
                        <li v-for="file in existingFiles" :key="file.id" class="flex items-center gap-2 text-[12px]">
                            <a class="min-w-0 flex-1 truncate text-ink hover:underline" :href="skillInputFileURL(taskId, file.id)">
                                {{ file.name }}
                            </a>
                            <span class="text-[10.5px] text-ink-faint">{{ (file.size / 1024 / 1024).toFixed(1) }} MB</span>
                        </li>
                    </ul>
                </div>

                <label class="flex cursor-pointer flex-col items-center justify-center gap-1 border border-dashed border-line bg-paper px-4 py-5 text-center hover:border-ink/25">
                    <span class="text-[12.5px] text-ink">选择本地文件</span>
                    <span class="text-[10.5px] text-ink-faint">支持 docx、pptx、pdf、图片、xlsx、md、txt</span>
                    <input ref="fileInput" class="hidden" type="file" multiple @change="pickFiles" />
                </label>

                <ul v-if="files.length" class="mt-2 space-y-1">
                    <li v-for="(file, index) in files" :key="`${file.name}-${index}`" class="flex items-center gap-2 text-[12px]">
                        <span class="min-w-0 flex-1 truncate text-ink">{{ file.name }}</span>
                        <span class="text-[10.5px] text-ink-faint">{{ (file.size / 1024 / 1024).toFixed(1) }} MB</span>
                        <button class="text-[11px] text-danger" type="button" @click="removeFile(index)">移除</button>
                    </li>
                </ul>

                <label class="mt-3 flex flex-col gap-1">
                    <span class="text-[10px] tracking-[0.08em] text-ink-faint uppercase">{{ isRework ? "返工意见 *" : "备注" }}</span>
                    <textarea
                        v-model="note"
                        class="field !text-[12.5px]"
                        rows="4"
                        :placeholder="isRework
                            ? '例如：第三章技术指标与合同不一致；请按上传的指标表重写，并补充验收标准'
                            : '例如：docx 是需求规格说明书，pptx 是公司蓝色模板；没有大纲'"
                    ></textarea>
                </label>

                <p v-if="error" class="mt-2 text-[11.5px] text-danger">{{ error }}</p>
            </div>

            <footer class="flex justify-end gap-2 border-t border-line px-5 py-3">
                <button class="btn-quiet !py-1.5 text-[12px]" type="button" @click="emit('close')">取消</button>
                <button class="btn-solid !py-1.5 text-[12px]" type="button" :disabled="!canSubmit || submitting" @click="submit">
                    {{ submitting ? "提交中…" : isRework ? "退回并重新执行" : "保存并继续执行" }}
                </button>
            </footer>
        </div>
    </div>
</template>
