<script setup lang="ts">
import VueOfficeExcel from "@vue-office/excel";
import "@vue-office/excel/lib/index.css";

defineProps<{ src: ArrayBuffer }>();
</script>

<template>
    <div class="h-full overflow-auto bg-white">
        <VueOfficeExcel :src="src" style="height: 100%" />
    </div>
</template>
