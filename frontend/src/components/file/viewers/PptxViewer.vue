<script setup lang="ts">
import VueOfficePptx from "@vue-office/pptx";

defineProps<{ src: ArrayBuffer }>();
</script>

<template>
    <div class="h-full overflow-auto bg-paper p-3">
        <VueOfficePptx :src="src" />
    </div>
</template>
