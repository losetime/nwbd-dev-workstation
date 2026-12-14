<script setup lang="ts">
import { computed, defineAsyncComponent, onUnmounted, ref, shallowRef, watch } from "vue";

import { artifactURL } from "@/@api/tasks";
import Modal from "@/components/ui/Modal.vue";

const DocxViewer = defineAsyncComponent(() => import("./viewers/DocxViewer.vue"));
const XlsxViewer = defineAsyncComponent(() => import("./viewers/XlsxViewer.vue"));
const PptxViewer = defineAsyncComponent(() => import("./viewers/PptxViewer.vue"));
const PdfViewer = defineAsyncComponent(() => import("./viewers/PdfViewer.vue"));
const ImageViewer = defineAsyncComponent(() => import("./viewers/ImageViewer.vue"));
const MarkdownViewer = defineAsyncComponent(() => import("./viewers/MarkdownViewer.vue"));

const MAX_PREVIEW_BYTES = 100 * 1024 * 1024;

const props = defineProps<{
    open: boolean;
    name: string;
    size?: number;
    taskId?: string;
    artifactId?: string;
    fileUrl?: string;
    /** 在线预览地址（kkFileView）；有值时优先用它，失败再回退本地渲染。 */
    previewEndpoint?: string;
    /** 直接给定的 kkFileView 预览地址（外部文件直链场景），优先于 previewEndpoint。 */
    previewUrl?: string;
}>();

const emit = defineEmits<{ close: [] }>();

const loading = ref(false);
const error = ref("");
const kind = ref<"kkfileview" | "docx" | "xlsx" | "pptx" | "pdf" | "image" | "markdown" | "unsupported" | "">("");
const frameUrl = ref("");
const buffer = shallowRef<ArrayBuffer | null>(null);
const text = ref("");
const imageUrl = ref("");

const downloadUrl = computed(() => {
    if (props.fileUrl) return props.fileUrl;
    if (props.taskId && props.artifactId) return artifactURL(props.taskId, props.artifactId);
    return "";
});

const extension = computed(() => {
    const name = props.name || "";
    const idx = name.lastIndexOf(".");
    return idx >= 0 ? name.slice(idx + 1).toLowerCase() : "";
});

const sizeText = computed(() => {
    if (!props.size || props.size <= 0) return "";
    if (props.size >= 1024 * 1024) return `${(props.size / 1024 / 1024).toFixed(1)} MB`;
    return `${Math.max(1, Math.round(props.size / 1024))} KB`;
});

function cleanup(): void {
    if (imageUrl.value) {
        URL.revokeObjectURL(imageUrl.value);
        imageUrl.value = "";
    }
    buffer.value = null;
    text.value = "";
    frameUrl.value = "";
}

async function load(): Promise<void> {
    cleanup();
    error.value = "";
    kind.value = "";
    loading.value = true;

    try {
        if (!props.open) return;

        // 优先走 kkFileView：直接给定的预览地址（外部文件直链），或后端签名直链。
        if (props.previewUrl) {
            frameUrl.value = props.previewUrl;
            kind.value = "kkfileview";
            return;
        }
        if (props.previewEndpoint) {
            try {
                const res = await fetch(props.previewEndpoint, { credentials: "same-origin" });
                if (res.ok) {
                    const body = (await res.json()) as { data?: { preview_url?: string } };
                    const link = body.data?.preview_url;
                    if (link) {
                        frameUrl.value = link;
                        kind.value = "kkfileview";
                        return;
                    }
                }
            } catch {
                // 预览服务不可用时回退到本地渲染
            }
        }

        if (props.size && props.size > MAX_PREVIEW_BYTES) {
            error.value = "文件超过 100 MB，请下载后查看";
            return;
        }
        const url = downloadUrl.value;
        if (!url) {
            error.value = "没有找到文件地址";
            return;
        }
        const ext = extension.value;
        const response = await fetch(url, { credentials: "same-origin" });
        if (!response.ok) {
            throw new Error(`读取文件失败（HTTP ${response.status}）`);
        }

        if (["png", "jpg", "jpeg", "gif", "webp", "bmp", "svg", "ico", "avif"].includes(ext)) {
            const blob = await response.blob();
            imageUrl.value = URL.createObjectURL(blob);
            kind.value = "image";
        } else if (ext === "md" || ext === "markdown") {
            text.value = await response.text();
            kind.value = "markdown";
        } else if (ext === "docx") {
            buffer.value = await response.arrayBuffer();
            kind.value = "docx";
        } else if (ext === "xlsx" || ext === "xls") {
            buffer.value = await response.arrayBuffer();
            kind.value = "xlsx";
        } else if (ext === "pptx") {
            buffer.value = await response.arrayBuffer();
            kind.value = "pptx";
        } else if (ext === "pdf") {
            buffer.value = await response.arrayBuffer();
            kind.value = "pdf";
        } else {
            kind.value = "unsupported";
            error.value = "暂不支持预览该文件类型，请下载查看";
        }
    } catch (err) {
        error.value = err instanceof Error ? err.message : "预览失败，请下载查看";
    } finally {
        loading.value = false;
    }
}

watch(
    () => props.open,
    (open) => {
        if (open) void load();
        else cleanup();
    },
);

watch(
    () => [props.artifactId, props.fileUrl, props.name, props.previewEndpoint, props.previewUrl],
    () => {
        if (props.open) void load();
    },
);

onUnmounted(cleanup);

function close(): void {
    emit("close");
}
</script>

<template>
    <Modal :open="open" :title="name || '文件预览'" width="min(1180px, 96vw)" body-class="p-0" @close="close">
        <div class="h-[76vh] bg-paper">
            <div v-if="loading" class="flex h-full items-center justify-center text-[13px] text-ink-faint">
                正在加载预览…
            </div>
            <div v-else-if="error" class="flex h-full flex-col items-center justify-center gap-3 px-6 text-center">
                <p class="text-[13px] text-ink-soft">{{ error }}</p>
                <a v-if="downloadUrl" class="btn-solid !py-1.5 text-[12px]" :href="downloadUrl" target="_blank" rel="noopener">
                    下载文件
                </a>
            </div>
            <iframe
                v-else-if="kind === 'kkfileview' && frameUrl"
                :src="frameUrl"
                class="h-full w-full border-0"
                allowfullscreen
            />
            <DocxViewer v-else-if="kind === 'docx' && buffer" :src="buffer" />
            <XlsxViewer v-else-if="kind === 'xlsx' && buffer" :src="buffer" />
            <PptxViewer v-else-if="kind === 'pptx' && buffer" :src="buffer" />
            <PdfViewer v-else-if="kind === 'pdf' && buffer" :src="buffer" />
            <ImageViewer v-else-if="kind === 'image' && imageUrl" :src="imageUrl" :name="name" />
            <MarkdownViewer v-else-if="kind === 'markdown'" :text="text" />
        </div>
        <template #footer>
            <span class="mr-auto self-center text-[11px] text-ink-faint">{{ sizeText }}</span>
            <a v-if="downloadUrl" class="btn-quiet !py-1.5 text-[12px]" :href="downloadUrl" target="_blank" rel="noopener">
                下载
            </a>
        </template>
    </Modal>
</template>
