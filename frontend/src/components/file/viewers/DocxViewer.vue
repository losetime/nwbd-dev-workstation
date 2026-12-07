<script setup lang="ts">
import VueOfficeDocx from "@vue-office/docx";
import "@vue-office/docx/lib/index.css";

defineProps<{ src: ArrayBuffer }>();
</script>

<template>
    <div class="h-full overflow-auto bg-paper p-3">
        <VueOfficeDocx :src="src" />
    </div>
</template>
