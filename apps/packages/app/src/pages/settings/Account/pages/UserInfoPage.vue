<template>
	<page-title-component :show-back="true" :title="t('account_info')" />
	<bt-scroll-area class="nav-height-scroll-area-conf" v-if="userInfo">
		<div
			v-show="usage"
			class="text-ink-1 resource-title"
			:class="deviceStore.isMobile ? 'text-subtitle1-m' : 'text-subtitle1'"
		>
			{{ t('resource_usage') }}
		</div>
		<adaptive-layout v-show="usage">
			<template v-slot:pc>
				<div
					class="row justify-between"
					style="
						grid-column-gap: 20px;
						display: grid;
						grid-template-columns: repeat(2, minmax(0, 1fr));
					"
				>
					<resource-limit
						:total="usage?.user_cpu_total"
						:usage="usage?.user_cpu_usage"
						:label="t('cpu_core')"
						unit-key="cpu"
					/>
					<resource-limit
						:total="usage?.user_memory_total"
						:usage="usage?.user_memory_usage"
						:label="t('memory_gi')"
						unit-key="memory"
					/>
				</div>
			</template>
			<template v-slot:mobile>
				<div>
					<resource-limit
						:total="usage?.user_cpu_total"
						:usage="usage?.user_cpu_usage"
						:label="t('cpu_core')"
						unit-key="cpu"
					/>
					<resource-limit
						class="q-mt-lg"
						:total="usage?.user_memory_total"
						:usage="usage?.user_memory_usage"
						:label="t('memory_gi')"
						unit-key="memory"
					/>
				</div>
			</template>
		</adaptive-layout>

		<div
			class="text-ink-1"
			:class="
				deviceStore.isMobile
					? 'text-subtitle1-m q-mt-lg'
					: 'text-subtitle1 q-mt-md'
			"
		>
			{{ t('account_details') }}
		</div>

		<bt-list>
			<bt-form-item :title="t('profile_avatar')" :margin-top="false">
				<q-avatar :size="`40px`">
					<TerminusAvatar
						:info="{
							terminusName: userInfo?.terminusName,
							avatar: userInfo?.avatar
						}"
						:size="40"
					/>
				</q-avatar>
			</bt-form-item>
			<bt-form-item
				:title="t('olares_ID')"
				:data="userInfo ? userInfo.terminusName : ''"
			/>
			<!--			<bt-form-item-->
			<!--				:title="t('email')"-->
			<!--				:data="userInfo ? userInfo.email : ''"-->
			<!--			/>-->
			<bt-form-item
				:title="t('state')"
				:data="
					userInfo.state === AccountStatus.Failed
						? t('Failed')
						: userInfo?.wizard_complete
						? userInfo.state
						: t('waiting_onBoard')
				"
			/>
			<!-- <bt-form-item
				:title="t('last_login_time')"
				:data="
					userInfo.last_login_time
						? getLocalTime(userInfo.last_login_time * 1000).format(
								'YYYY-MM-DD HH:mm'
						  )
						: '--'
				"
			/> -->
			<bt-form-item
				:title="t('create_time')"
				:data="
					getLocalTime(userInfo.creation_timestamp * 1000).format(
						'YYYY-MM-DD HH:mm'
					)
				"
			/>
			<bt-form-item
				:title="t('roles')"
				:width-separator="false"
				:data="
					userInfo
						? userInfo.roles.length
							? getRoleName(userInfo.roles.join('/'))
							: ''
						: ''
				"
			/>
		</bt-list>

		<bt-list
			v-if="
				userInfo.state !== AccountStatus.Failed &&
				!userInfo?.wizard_complete &&
				managerPermission
			"
		>
			<bt-form-item
				:title="t('reset_password')"
				:chevronRight="true"
				:margin-top="false"
				:width-separator="false"
				@click="resetPassword"
			/>
		</bt-list>

		<bt-list v-if="!userInfo?.wizard_complete && activationURL">
			<AdaptiveLayout>
				<template v-slot:pc>
					<bt-form-item
						:title="t('wizard_url')"
						:width-separator="false"
						:data="activationURL"
					/>
				</template>
				<template v-slot:mobile>
					<bt-form-item :title="t('wizard_url')" :width-separator="false">
						<div
							class="row items-center justify-end"
							@click="setCopyInfo(activationURL)"
						>
							<div
								style="
									max-width: 130px;
									overflow: hidden;
									white-space: nowrap;
									text-overflow: ellipsis;
								"
								class="text-body-3 text-ink-3"
							>
								{{ activationURL }}
							</div>
							<q-icon name="sym_r_content_copy" size="24px" />
						</div>
					</bt-form-item>
				</template>
			</AdaptiveLayout>
		</bt-list>

		<bt-list
			v-if="
				userInfo.state !== AccountStatus.Failed &&
				userInfo?.wizard_complete &&
				!isDemo &&
				(managerPermission || isCurrentUser)
			"
		>
			<bt-form-item
				v-if="managerPermission"
				:title="t('reset_password')"
				:margin-top="false"
				:width-separator="false"
				:chevron-right="true"
				@click="resetPassword"
			/>
			<bt-form-item
				v-if="isCurrentUser"
				:title="t('change_password')"
				:margin-top="false"
				:width-separator="false"
				:chevron-right="true"
				@click="updatePassword"
			/>
		</bt-list>

		<div class="row justify-end q-mb-lg" style="margin-top: 24px">
			<ListBottomFuncBtn
				v-if="managerPermission"
				@funcClick="deleteUser"
				:title="t('delete_user')"
				:class="userInfo.state === AccountStatus.Failed ? '' : 'q-mr-lg'"
			/>

			<ListBottomFuncBtn
				v-if="managerPermission && userInfo.state !== AccountStatus.Failed"
				@funcClick="changeQuota"
				:title="t('modify_limits')"
			/>
		</div>
	</bt-scroll-area>
</template>

<script setup lang="ts">
import ReminderDialogComponent from 'src/components/settings/ReminderDialogComponent.vue';
import PageTitleComponent from 'src/components/settings/PageTitleComponent.vue';
import ListBottomFuncBtn from 'src/components/settings/ListBottomFuncBtn.vue';
import UpdateUserPassworDialog from '../dialog/UpdateUserPassworDialog.vue';
import ResourceLimit from 'src/components/settings/user/ResourceLimit.vue';
import AdaptiveLayout from 'src/components/settings/AdaptiveLayout.vue';
import UpdateUserQuotaDialog from './dialog/UpdateUserQuotaDialog.vue';
import BtFormItem from 'src/components/settings/base/BtFormItem.vue';
import BtList from 'src/components/settings/base/BtList.vue';
import { useUsersStore } from 'src/stores/settings/users';
import { computed, onMounted, onUnmounted, ref, watch } from 'vue';
import { copyToClipboard, Loading, useQuasar } from 'quasar';
import {
	notifyFailed,
	notifySuccess,
	notifyWarning
} from 'src/utils/settings/btNotify';
import { isAxiosError } from 'axios';
import { useDeviceStore } from 'src/stores/settings/device';
import { useMeStore } from 'src/stores/settings/me';
import { useTerminusStore } from 'src/stores/terminus';
import { getLocalTime } from 'src/utils/settings/utils';
import { getRoleName, OLARES_ROLE } from 'src/constant';
import { passwordAddSort } from 'src/utils/account';
import { useRoute, useRouter } from 'vue-router';
import { generatePasword, wizardActivationURL } from '../utils';
import { useI18n } from 'vue-i18n';
import { AccountInfo, AccountStatus } from 'src/constant/global';
import {
	get_cluster_resource,
	get_user_resource,
	UserUsage
} from 'src/types/resource';

import { useWebsocketManager2Store } from 'src/stores/websocketManager2';

const usersStore = useUsersStore();
const meStore = useMeStore();
const terminusStore = useTerminusStore();
const deviceStore = useDeviceStore();
const { t } = useI18n();

const quasar = useQuasar();
const Route = useRoute();
const router = useRouter();

const userInfo = ref<AccountInfo | undefined>(
	usersStore.getUserByName(Route.params.name as string)
);
const activationURL = computed(() =>
	wizardActivationURL(
		userInfo.value?.wizard_address,
		userInfo.value?.wizard_local_address
	)
);

console.log(userInfo.value);
console.log(meStore.user.name);
const usage = ref<UserUsage | undefined>(undefined);

async function changeQuota() {
	quasar
		.dialog({
			component: UpdateUserQuotaDialog,
			componentProps: {
				cpu: userInfo.value?.cpu_limit,
				memory: Number(
					userInfo.value?.memory_limit.slice(
						0,
						userInfo.value?.memory_limit.length - 1
					)
				)
			}
		})
		.onOk(async (data) => {
			if (!userInfo.value) {
				return;
			}
			try {
				await usersStore.update_account_quoto(userInfo.value.name, {
					memory_limit: data.memoryLimit + 'G',
					cpu_limit: '' + data.cpuLimit
				});
				await usersStore.update_account_info(userInfo.value.name);
				userInfo.value = usersStore.getUserByName(userInfo.value.name);

				if (usage.value) {
					usage.value = {
						...usage.value,
						user_cpu_total: data.cpuLimit,
						user_memory_total: String(Number(data.memoryLimit) * 1e9)
					};
				}
			} catch (e: any) {
				console.log(e);
			}
		});
}

const managerPermission = computed(() => {
	return meStore.canManageAccount(userInfo.value);
});

const isCurrentUser = computed(() => {
	return meStore.isCurrentAccount(userInfo.value);
});

const isDemo = computed(() => {
	return !!process.env.DEMO;
});

let deletion: AbortController | undefined;

const stopAccountDeletion = () => {
	if (!deletion) {
		return;
	}
	const request = deletion;
	deletion = undefined;
	request.abort();
	Loading.hide();
};

const deleteUser = () => {
	if (!userInfo.value || !managerPermission.value || deletion) {
		return;
	}

	const userName = userInfo.value.name;
	quasar
		.dialog({
			component: ReminderDialogComponent,
			componentProps: {
				title: t('delete_user_title', {
					account: userInfo.value.name
				}),
				message: t('delete_user_message', {
					account: userName
				}),
				useCancel: true,
				confirmText: t('confirm'),
				cancelText: t('cancel')
			}
		})
		.onOk(() => {
			void deleteUserSureAction(userName);
		});
};

const deleteUserSureAction = async (userName: string) => {
	if (deletion || Route.params.name !== userName || !managerPermission.value) {
		return;
	}
	const request = new AbortController();
	deletion = request;
	const timeout = setTimeout(() => request.abort(), 120_000);
	let submitted = false;
	let pollTimer: ReturnType<typeof setTimeout> | undefined;
	const pause = () =>
		new Promise<void>((resolve) => {
			const done = () => {
				clearTimeout(pollTimer);
				request.signal.removeEventListener('abort', done);
				resolve();
			};
			request.signal.addEventListener('abort', done, { once: true });
			pollTimer = setTimeout(done, 4000);
		});

	Loading.show();
	try {
		await usersStore.delete_account(userName, request.signal);
		submitted = true;
		while (deletion === request && !request.signal.aborted) {
			const result = await usersStore.get_account_status(
				userName,
				request.signal
			);
			if (deletion !== request || request.signal.aborted) {
				break;
			}
			if (result?.name !== userName || !result.status) {
				throw new Error('Invalid account deletion status');
			}
			if (result.status === AccountStatus.Deleted) {
				usersStore.removeLocalAccount(userName);
				useWebsocketManager2Store().apply('usersUpdate', {
					type: 'delete',
					username: userName
				});
				await router.replace('/user');
				return;
			}
			await pause();
		}
		if (deletion === request) {
			notifyWarning(t('account_delete_status_pending'));
		}
	} catch (error) {
		if (deletion !== request) {
			return;
		}
		const status = isAxiosError(error) ? error.response?.status : undefined;
		if (submitted || request.signal.aborted || !status) {
			notifyWarning(t('account_delete_status_pending'));
		} else {
			notifyFailed(t('account_delete_request_failed', { status }));
		}
	} finally {
		clearTimeout(timeout);
		clearTimeout(pollTimer);
		if (deletion === request) {
			deletion = undefined;
			Loading.hide();
		}
	}
};

const updatePassword = () => {
	quasar.dialog({
		component: UpdateUserPassworDialog,
		componentProps: Route.params
	});
};

const resetPassword = async () => {
	if (!userInfo.value) {
		return;
	}
	quasar
		.dialog({
			component: ReminderDialogComponent,
			componentProps: {
				title: t('reset_password'),
				message: t('Are you sure to reset password for', {
					olaresName: userInfo.value.terminusName
				}),
				confirmText: t('confirm'),
				cancelText: t('cancel')
			}
		})
		.onOk(async () => {
			const password = generatePasword();
			try {
				await usersStore.reset_account_password({
					password: passwordAddSort(
						password,
						terminusStore.terminusInfo.osVersion
					),
					current_password: '',
					username: userInfo.value?.name
				});
				quasar.dialog({
					component: ReminderDialogComponent,
					componentProps: {
						title: t('reset_password_successfully'),
						message: t('new_password_is', {
							password
						}),
						useCancel: false
					}
				});
			} catch (error: any) {
				if (error) {
					// quasar.notify(error.message);
				}
			}
		});
};

let updateUserInfoInterval: NodeJS.Timeout | null = null;

async function executeUpdateAccount(username: string) {
	try {
		await usersStore.update_account_info(username);
		userInfo.value = usersStore.getUserByName(Route.params.name as string);

		if (userInfo.value?.wizard_complete) {
			stopUserInfoPolling();
		}
	} catch (e) {
		console.log('Account info update failed:', e);
	}
}

function stopUserInfoPolling() {
	if (updateUserInfoInterval) {
		clearInterval(updateUserInfoInterval);
		updateUserInfoInterval = null;
	}
}

function startUserInfoPolling(username: string) {
	if (updateUserInfoInterval || userInfo.value?.wizard_complete) {
		return;
	}

	updateUserInfoInterval = setInterval(() => {
		executeUpdateAccount(username);
	}, 30000);
}

async function updateUserInfo(username: string) {
	try {
		userInfo.value = usersStore.getUserByName(Route.params.name as string);
		executeUpdateAccount(username);

		if (userInfo.value?.roles.find((r: any) => r === OLARES_ROLE.OWNER)) {
			get_cluster_resource().then((res: any) => {
				usage.value = res;
			});
		} else {
			get_user_resource(username).then((res: any) => {
				usage.value = res;
			});
		}

		if (!userInfo.value?.wizard_complete) {
			startUserInfoPolling(username);
		}
	} catch (e) {
		console.log(e);
	}
}

watch(
	() => Route.params.name,
	async (val) => {
		const username = val as string;
		stopAccountDeletion();
		stopUserInfoPolling();
		await updateUserInfo(username);
	}
);

onMounted(() => {
	const username = Route.params.name as string;
	updateUserInfo(username);
});

onUnmounted(() => {
	stopAccountDeletion();
	stopUserInfoPolling();
});

const setCopyInfo = (info: string) => {
	copyToClipboard(info).then(() => {
		notifySuccess(t('copy_successfully'));
	});
};
</script>

<style scoped lang="scss">
.resource-title {
	margin-top: 12px;
	margin-bottom: 8px;
}
</style>
