<script setup lang="ts">
// Keep the native editor's incomplete state (e.g. "-", a decimal separator)
// distinct from intentionally clearing an optional value.
defineProps<{modelValue:number|''}>()
const emit=defineEmits<{'update:modelValue':[value:number|'']}>()
function input(event:Event){
  const el=event.target as HTMLInputElement
  emit('update:modelValue', el.validity.badInput?NaN:el.value===''?'':el.valueAsNumber)
}
</script>
<template>
  <input type="number" :value="Number.isNaN(modelValue)?'':modelValue" @input="input">
</template>
