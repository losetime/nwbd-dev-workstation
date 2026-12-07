<script setup lang="ts">
import VueOfficePdf from "@vue-office/pdf";

defineProps<{ src: ArrayBuffer }>();
</script>

<template>
    <div class="h-full overflow-hidden bg-paper">
        <VueOfficePdf :src="src" style="height: 100%" />
    </div>
</template>
