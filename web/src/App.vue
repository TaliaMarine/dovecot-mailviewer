<script setup lang="ts">
import { useThemeMode } from '@/theme/useThemeMode'

useThemeMode()
</script>

<template>
  <v-app>
    <router-view />
  </v-app>
</template>
