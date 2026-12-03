<script setup lang="ts">
defineProps<{ label: string }>();
</script>

<template>
  <svg class="session-busy" viewBox="0 0 24 24" role="status" :aria-label="label">
    <title>{{ label }}</title>
    <circle class="session-busy-track" cx="12" cy="12" r="9" />
    <circle class="session-busy-arc" cx="12" cy="12" r="9" />
  </svg>
</template>
