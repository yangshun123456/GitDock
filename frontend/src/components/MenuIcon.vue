<script setup lang="ts">
export type MenuIconName =
  | 'new-file'
  | 'new-folder'
  | 'paste'
  | 'import-file'
  | 'copy'
  | 'cut'
  | 'rename'
  | 'copy-path'
  | 'git-history'
  | 'git-range-history'
  | 'git-blame'
  | 'refresh'
  | 'reveal'
  | 'locate'
  | 'delete'
  | 'select-all'
  | 'close'

defineProps<{
  name: MenuIconName
}>()
</script>

<template>
  <svg
    class="w-[15px] h-[15px] shrink-0"
    viewBox="0 0 16 16"
    fill="none"
    stroke="currentColor"
    stroke-width="1.35"
    stroke-linecap="round"
    stroke-linejoin="round"
    aria-hidden="true"
  >
    <!-- New File -->
    <template v-if="name === 'new-file'">
      <path d="M3.5 2.5h5.5L12.5 6v7.5a1 1 0 0 1-1 1h-8a1 1 0 0 1-1-1v-10a1 1 0 0 1 1-1z" />
      <path d="M9 2.5V6h3.5" />
      <path d="M7.5 8.5v3.5M5.75 10.25h3.5" />
    </template>

    <!-- New Folder -->
    <template v-else-if="name === 'new-folder'">
      <path d="M2 4.25A1.25 1.25 0 0 1 3.25 3h3.1l1.2 1.35h5.2A1.25 1.25 0 0 1 14 5.6v6.15A1.25 1.25 0 0 1 12.75 13h-9.5A1.25 1.25 0 0 1 2 11.75v-7.5z" />
      <path d="M8 7v3.4M6.3 8.7h3.4" />
    </template>

    <!-- Paste (Clipboard) -->
    <template v-else-if="name === 'paste'">
      <rect x="5.25" y="2" width="5.5" height="2.4" rx="0.8" />
      <path d="M5.25 3.2H4a1 1 0 0 0-1 1v8.8a1 1 0 0 0 1 1h8a1 1 0 0 0 1-1V4.2a1 1 0 0 0-1-1h-1.25" />
      <path d="M5.75 7.75h4.5M5.75 10.5h3.2" />
    </template>

    <!-- Import File (Tray + Down Arrow) -->
    <template v-else-if="name === 'import-file'">
      <path d="M8 2.5v6.8" />
      <path d="M5.4 6.9 8 9.5l2.6-2.6" />
      <path d="M2.5 10.2v2.1A1.2 1.2 0 0 0 3.7 13.5h8.6a1.2 1.2 0 0 0 1.2-1.2v-2.1" />
    </template>

    <!-- Copy (Overlapping Sheets) -->
    <template v-else-if="name === 'copy'">
      <rect x="5.5" y="5.5" width="8" height="8" rx="1.2" />
      <path d="M10.5 5.5V3.7a1.2 1.2 0 0 0-1.2-1.2H3.7a1.2 1.2 0 0 0-1.2 1.2v5.6a1.2 1.2 0 0 0 1.2 1.2h1.8" />
    </template>

    <!-- Cut (Scissors) -->
    <template v-else-if="name === 'cut'">
      <circle cx="4.5" cy="4.5" r="1.75" />
      <circle cx="4.5" cy="11.5" r="1.75" />
      <path d="M6 5.5 13 11.5M6 10.5 13 4.5" />
    </template>

    <!-- Rename (Pencil) -->
    <template v-else-if="name === 'rename'">
      <path d="M10.8 2.8a1.45 1.45 0 0 1 2.05 2.05L6.1 11.6l-2.9.8.8-2.9 6.8-6.7z" />
      <path d="M9.6 4l2.05 2.05" />
    </template>

    <!-- Copy Path / Reference -->
    <template v-else-if="name === 'copy-path'">
      <path d="M6.7 9.3a2.6 2.6 0 0 0 3.68 0l2.12-2.12a2.6 2.6 0 0 0-3.68-3.68L7.6 4.7" />
      <path d="M9.3 6.7a2.6 2.6 0 0 0-3.68 0L3.5 8.82a2.6 2.6 0 0 0 3.68 3.68l1.22-1.2" />
    </template>

    <!-- Git History (WebStorm Show History: CCW Arrow + Clock) -->
    <template v-else-if="name === 'git-history'">
      <path d="M2.6 7.8a5.4 5.4 0 1 0 1.4-3.6L2.5 5.6" />
      <path d="M2.5 2.8v2.8h2.8" />
      <path d="M8 5.2V8l2 1.2" />
    </template>

    <!-- Git Selection / Line Range History -->
    <template v-else-if="name === 'git-range-history'">
      <path d="M2.5 3.5h9M2.5 6.8h4.5M2.5 10.1h3.5" />
      <circle cx="11.1" cy="10.8" r="3.1" />
      <path d="M11.1 9.2v1.7l1.1.7" />
    </template>

    <!-- Git Blame (WebStorm Annotate Gutter Column) -->
    <template v-else-if="name === 'git-blame'">
      <rect x="2.2" y="2.5" width="11.6" height="11" rx="1.4" />
      <path d="M6.2 2.5v11" />
      <path d="M8.5 5.5h3.2M8.5 8h3.2M8.5 10.5h2.2" />
      <path d="M4.2 5.5v.01M4.2 8v.01M4.2 10.5v.01" stroke-width="1.8" />
    </template>

    <!-- Refresh -->
    <template v-else-if="name === 'refresh'">
      <path d="M13.2 8a5.2 5.2 0 1 1-1.35-3.5" />
      <path d="M13.2 2.7v2.8h-2.8" />
    </template>

    <!-- Reveal in Finder / Explorer -->
    <template v-else-if="name === 'reveal'">
      <path d="M2 4.25A1.25 1.25 0 0 1 3.25 3h3l1.2 1.3h5.3A1.25 1.25 0 0 1 14 5.55v1.6" />
      <path d="M2 4.5v7.25A1.25 1.25 0 0 0 3.25 13h4.5" />
      <path d="M9.5 13.5 14 9m0 0h-3.2M14 9v3.2" />
    </template>

    <!-- Locate in Project Tree -->
    <template v-else-if="name === 'locate'">
      <circle cx="8" cy="8" r="4.3" />
      <circle cx="8" cy="8" r="1.2" fill="currentColor" stroke="none" />
      <path d="M8 1.8v1.9M8 12.3v1.9M1.8 8h1.9M12.3 8h1.9" />
    </template>

    <!-- Delete (Trash) -->
    <template v-else-if="name === 'delete'">
      <path d="M3 4.5h10" />
      <path d="M6 4.5V3.3a.8.8 0 0 1 .8-.8h2.4a.8.8 0 0 1 .8.8v1.2" />
      <path d="M4.3 4.5l.6 8.1a1 1 0 0 0 1 .9h4.2a1 1 0 0 0 1-.9l.6-8.1" />
      <path d="M6.8 7.2v3.8M9.2 7.2v3.8" />
    </template>

    <!-- Select All -->
    <template v-else-if="name === 'select-all'">
      <path d="M2.5 5V3.5a1 1 0 0 1 1-1H5M11 2.5h1.5a1 1 0 0 1 1 1V5M13.5 11v1.5a1 1 0 0 1-1 1H11M5 13.5H3.5a1 1 0 0 1-1-1V11" />
      <path d="M5.5 6h5M5.5 8.2h5M5.5 10.4h3.2" />
    </template>

    <!-- Close -->
    <template v-else-if="name === 'close'">
      <path d="M4.2 4.2 11.8 11.8M11.8 4.2 4.2 11.8" />
    </template>
  </svg>
</template>
