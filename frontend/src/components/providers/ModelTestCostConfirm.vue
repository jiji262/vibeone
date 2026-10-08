<script setup>
import Modal from "@/components/ui/Modal.vue";
import { useModelTestCostConfirm } from "@/composables/useModelTestCostConfirm";

// 批量测速前的费用确认（C20）：父组件经 ref 调 confirm(count)，返回用户是否继续。
const { visible, count, dontAskAgain, confirm, settle } = useModelTestCostConfirm();

defineExpose({ confirm });
</script>

<template>
  <Modal
    :visible="visible"
    :title="`将测试 ${count} 个模型`"
    content="测速会给每个模型发一次真实的生成请求，按渠道正常计费；开了思考的模型还会产生思考 token。"
    confirm-text="继续测试"
    @confirm="settle(true)"
    @cancel="settle(false)"
  >
    <label class="center-row mt-4 w-fit cursor-pointer gap-2 text-[14px] text-ink-2">
      <input
        type="checkbox"
        class="size-4 cursor-pointer accent-accent"
        :checked="dontAskAgain"
        @change="dontAskAgain = $event.target.checked"
      />
      不再提示
    </label>
  </Modal>
</template>
