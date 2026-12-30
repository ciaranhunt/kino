<script setup lang="ts">
import { ref, watch } from "vue";
import { Play } from "lucide-vue-next";
import { type Item, art, label, clock } from "./store";
const { item } = defineProps<{ item: Item }>();
const failed = ref(false);
watch(
  () => art(item),
  () => {
    failed.value = false;
  },
);
</script>
<template>
  <a
    class="card"
    :href="'/items/' + item.id + (item.positionMs ? '/play' : '')"
  >
    <div
      class="cover"
      :style="{
        '--h': (item.title.charCodeAt(0) * 37 + item.title.length * 21) % 360,
      }"
    >
      <img
        v-if="item.hasArtwork && !failed"
        :src="art(item)"
        alt=""
        loading="lazy"
        @error="failed = true"
      />
      <strong v-else>{{ item.title }}</strong>
      <span class="hover"><Play fill="currentColor" /></span>
      <progress
        v-if="item.positionMs"
        :value="item.positionMs"
        :max="item.durationMs"
      />
    </div>
    <b>{{ item.title }}</b
    ><small>{{
      item.positionMs
        ? "已看 " + clock(item.positionMs)
        : [label(item), item.year].filter(Boolean).join(" · ")
    }}</small>
  </a>
</template>
