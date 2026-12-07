<script setup lang="ts">
defineProps<{ src: string; name?: string }>();
</script>

<template>
    <div class="flex h-full items-center justify-center overflow-auto bg-paper p-4">
        <a :href="src" target="_blank" rel="noopener" :title="name || '查看原图'">
            <img :src="src" :alt="name || '图片预览'" class="max-h-full max-w-full object-contain shadow-sm" />
        </a>
    </div>
</template>
