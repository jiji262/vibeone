<template>
  <Activation v-if="isActivationRoute" />
  <MainLayout v-else />
  <MessageProvider />
  <Modal

    :visible="modalState.visible"
    :title="modalState.title"
    :content="modalState.content"
    :kicker="modalState.kicker"
    :confirm-text="modalState.confirmText"
    :cancel-text="modalState.cancelText"
    :show-cancel="modalState.showCancel"
    :danger="modalState.danger"
    :confirm-disabled="modalState.confirmDisabled"
    :extra-text="modalState.extraText"
    @confirm="resolveModal(true)"
    @cancel="resolveModal(false)"
    @extra="resolveModal('extra')"
  />
  <Modal
    v-if="showUpdatePrompt"
    :visible="appState.updatePromptVisible"
    :title="updateViewState.promptTitle"
    :content="updateViewState.promptContent"
    :confirm-text="updateViewState.promptConfirmText"
    :cancel-text="updateViewState.promptCancelText"
    :show-cancel="updateViewState.promptShowCancel"
    :confirm-disabled="appState.updatePromptBusy"
    @confirm="confirmUpdatePrompt"
    @cancel="dismissUpdatePrompt"
  />
  <InputModal
    :visible="inputModalState.visible"
    :title="inputModalState.title"
    :content="inputModalState.content"
    :placeholder="inputModalState.placeholder"
    :model-value="inputModalState.value"
    @update:model-value="inputModalState.value = $event"
    @confirm="resolveInputModal(true)"
    @cancel="resolveInputModal(false)"
  />
</template>
<script setup>
import MainLayout from "@/layouts/MainLayout.vue";
import Activation from "@/views/Activation.vue";
import Modal from "@/components/ui/Modal.vue";
import MessageProvider from "@/components/ui/MessageProvider.vue";
import { modalState, resolveModal } from "@/composables/useModal";

import InputModal from "@/components/ui/InputModal.vue";
import { inputModalState, resolveInputModal } from "@/composables/useInputModal";
import { appState, confirmUpdatePrompt, dismissUpdatePrompt, updateViewState } from "@/state/appState";
import { canHostUpdatePrompt } from "@/state/updatePrompt";
import { isSecondaryWindow } from "@/utils/bootRoute";
import { computed } from "vue";
import { useRoute } from "vue-router";

const route = useRoute();
const showUpdatePrompt = computed(() => canHostUpdatePrompt(route, isSecondaryWindow));
const isActivationRoute = computed(() => route.path === "/activate");
</script>
