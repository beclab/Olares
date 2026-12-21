<template>
	<div class="row justify-evenly account_box">
		<div
			class="q-pa-md wrap account_center"
			style="word-wrap: break-word"
			v-if="wizardStatus !== 'network_activate_failed'"
			role="status"
		>
			<div class="boot_justify">
				<animationPage
					:picture="pictureImg"
					:certificate="certificateImg"
					:isAnimated="true"
				/>
			</div>
			<p class="get-text">{{ t('network_title') }}</p>
			<div>
				<p class="account_please_text please_text">
					{{ t('network_content') }}
				</p>
			</div>
		</div>
		<div
			class="q-pa-md wrap account_center"
			role="alert"
			style="word-wrap: break-word; min-height: auto"
			v-else
		>
			<div class="boot_justify1">
				<q-img
					src="../../../../assets/wizard-web/wizard_failed.jpg"
					class="account_img"
				/>
			</div>
			<p class="get-text">{{ t('network_failed_title') }}</p>
			<p v-if="failure" class="account_please_text please_text">
				{{ failure }}
			</p>
			<p class="account_please_text please_text">
				{{ t('network_failed_content') }}
			</p>
		</div>
	</div>
</template>

<script lang="ts" setup>
import { computed } from 'vue';
import { useI18n } from 'vue-i18n';
import animationPage from '../animation.vue';

const props = defineProps({
	wizardStatus: String,
	networkError: String
});

const pictureImg = require('../../../../assets/wizard-web/wizard_waikuang.png');
const certificateImg = require('../../../../assets/wizard-web/wizard_certificate.png');

const { t } = useI18n();

const failure = computed(() => {
	switch (props.networkError) {
		case 'proxy_crash_loop':
			return t('network_proxy_crash_loop');
		case 'proxy_timeout':
			return t('network_proxy_timeout');
		case 'entry_timeout':
			return t('network_entry_timeout');
		case 'certificate_timeout':
			return t('network_certificate_timeout');
		default:
			return '';
	}
});
</script>
