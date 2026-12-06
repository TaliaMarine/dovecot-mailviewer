<script setup lang="ts">
// A calm full-page message for the states that are not "your mail": denied, sign-in failed, server unreachable.
defineProps<{ title: string }>()
</script>

<template>
  <main class="page">
    <div class="envelope" aria-hidden="true" />
    <section class="card" aria-labelledby="status-title">
      <p class="brand">Franking</p>
      <h1 id="status-title">{{ title }}</h1>
      <div class="body"><slot /></div>
      <div class="actions"><slot name="actions" /></div>
    </section>
  </main>
</template>

<style scoped>
.page {
  position: relative;
  min-height: 100dvh;
  display: grid;
  place-items: center;
  padding: 24px 16px;
  background: var(--frk-paper);
  color: var(--frk-ink);
}
/* The security-envelope pattern appears in empty states only (12 §1.2). */
.envelope {
  position: absolute;
  inset: 0;
  opacity: 0.55;
  background-image:
    repeating-linear-gradient(45deg, color-mix(in srgb, var(--frk-registered) 9%, transparent) 0 1px, transparent 1px 7px),
    repeating-linear-gradient(-45deg, color-mix(in srgb, var(--frk-registered) 9%, transparent) 0 1px, transparent 1px 7px);
  mask-image: radial-gradient(ellipse at center, transparent 22%, black 92%);
}
.card {
  position: relative;
  width: min(440px, 100%);
  box-sizing: border-box;
  padding: 28px;
  background: var(--frk-paper);
  border: 1px solid var(--frk-hairline);
  border-radius: var(--frk-radius-float);
}
.brand {
  margin: 0 0 12px;
  font-weight: 700;
  color: var(--frk-registered);
}
h1 {
  margin: 0 0 12px;
  font-size: 23px;
  line-height: 1.25;
  text-wrap: balance;
}
.body {
  color: var(--frk-ink);
  line-height: 1.55;
  text-wrap: pretty;
}
.body :deep(p) {
  margin: 0 0 12px;
}
.actions {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  margin-top: 20px;
}
.actions :deep(button),
.actions :deep(a) {
  all: unset;
  box-sizing: border-box;
  cursor: pointer;
  padding: 8px 14px;
  border-radius: var(--frk-radius-control);
  border: 1px solid var(--frk-hairline);
  font-weight: 600;
}
.actions :deep(.primary) {
  background: var(--frk-registered);
  border-color: var(--frk-registered);
  color: var(--frk-on-accent);
}
.actions :deep(button:hover),
.actions :deep(a:hover) {
  background: var(--frk-hover);
}
.actions :deep(.primary:hover) {
  background: var(--frk-registered);
  filter: brightness(1.1);
}
.actions :deep(button:focus-visible),
.actions :deep(a:focus-visible) {
  outline: 2px solid var(--frk-registered);
  outline-offset: 2px;
}
</style>
