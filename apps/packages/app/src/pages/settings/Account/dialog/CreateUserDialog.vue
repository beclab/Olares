<template>
	<bt-custom-dialog
		ref="CustomRef"
		:title="t('create_account')"
		:skip="false"
		:ok="t('add')"
		:cancel="t('cancel')"
		size="medium"
		:platform="deviceStore.platform"
		:ok-disabled="!enableCreate"
		@onSubmit="createUserName"
	>
		<div>
			<terminus-edit
				v-model="userName"
				:label="t('olares_ID')"
				:show-password-img="false"
				style="width: 100%"
				class=""
				:is-error="userName.length > 0 && usernameRule(userName).length > 0"
				:error-message="usernameRule(userName)"
			/>
			<div class="text-body3 text-ink-3 q-mt-xs">
				{{ t('add_user_olares_id_desc') }}
			</div>
			<div class="text-body3 text-ink-3 q-mt-md">
				{{ t('roles') }}
			</div>
			<bt-select
				v-model="newRole"
				:options="roleOptions"
				:border="true"
				color="text-blue-default"
			/>

			<terminus-edit
				v-model="cpuLimit"
				:label="t('cpu')"
				:show-password-img="false"
				class="q-mt-md"
				:is-error="cpuLimit.length > 0 && cpuLimitRule(cpuLimit).length > 0"
				:error-message="cpuLimitRule(cpuLimit)"
			>
				<template v-slot:right>
					<edit-number-right-slot v-model="cpuLimit" label="core" />
				</template>
			</terminus-edit>

			<terminus-edit
				v-model="memoryLimit"
				:label="t('memory')"
				:show-password-img="false"
				class="q-mt-md"
				:is-error="
					memoryLimit.length > 0 && memoryLimitRule(memoryLimit).length > 0
				"
				:error-message="memoryLimitRule(memoryLimit)"
			>
				<template v-slot:right>
					<edit-number-right-slot v-model="memoryLimit" label="GiB" />
				</template>
			</terminus-edit>
		</div>
	</bt-custom-dialog>
</template>

<script setup lang="ts">
import { useQuasar, Loading } from 'quasar';
import { ref, onUnmounted, computed } from 'vue';
import ReminderDialogComponent from 'src/components/settings/ReminderDialogComponent.vue';
import { useUsersStore } from 'src/stores/settings/users';
import { useDIDStore } from 'src/stores/settings/did';
import TerminusEdit from 'src/components/settings/base/TerminusEdit.vue';
import EditNumberRightSlot from 'src/components/settings/EditNumberRightSlot.vue';
import { notifyFailed, notifySuccess } from 'src/utils/settings/btNotify';
import { useDeviceStore } from 'src/stores/settings/device';
import { AccountModifyStatus, AccountStatus } from 'src/constant/global';
import { generatePasword, wizardActivationURL } from '../utils';
import { useI18n } from 'vue-i18n';
import { passwordAddSort } from 'src/utils/account';
import { useMeStore } from 'src/stores/settings/me';
import { useTerminusStore } from 'src/stores/terminus';
import { OLARES_ROLE, SelectorProps } from 'src/constant';
import BtSelect from 'src/components/base/BtSelect.vue';
import { getApplication } from 'src/application/base';
import { useWebsocketManager2Store } from 'src/stores/websocketManager2';
import { useClusterQuotaLimit } from 'src/pages/settings/Account/useClusterQuotaLimit';

const { t } = useI18n();

const PASSWORD_RULE = {
	ALL_RULE:
		'^(.*[a-z].*[A-Z].*[0-9].*)$|^(.*[a-z].*[0-9].*[A-Z].*)$|^(.*[A-Z].*[a-z].*[0-9].*)$|^(.*[A-Z].*[0-9].*[a-z].*)$|^(.*[0-9].*[a-z].*[A-Z].*)$|^(.*[0-9].*[A-Z].*[a-z].*)$|^(\$2[ayb]\$.{56})$'
};
const allRule = new RegExp(PASSWORD_RULE.ALL_RULE);

const userName = ref('');
// const email = ref('');

const cpuLimit = ref('1');
const memoryLimit = ref('4');

const accountStore = useUsersStore();
const didStore = useDIDStore();
const meStore = useMeStore();
const terminusStore = useTerminusStore();

const quasar = useQuasar();
const deviceStore = useDeviceStore();
const newRole = ref();
const roleOptions = computed(() => {
	if (meStore.user.owner_role === OLARES_ROLE.OWNER) {
		return [
			{
				label: t('admin'),
				value: OLARES_ROLE.ADMIN
			},
			{
				label: t('member'),
				value: OLARES_ROLE.NORMAL
			}
		];
	} else {
		return [
			{
				label: t('member'),
				value: OLARES_ROLE.NORMAL
			}
		] as SelectorProps[];
	}
});

let password = '';

const CustomRef = ref();
const { canSave, cpuMaxError, memoryMaxError } = useClusterQuotaLimit();

let checkAccountCreateProgress: any = null;

function refreshUserListAsync() {
	accountStore.get_accounts();
}

const createUserName = async () => {
	if (userName.value.length === 0) {
		return;
	}

	if (!newRole.value) {
		return;
	}

	const adminDomain = terminusStore.olaresId.split('@')[1];

	let splitUserName = userName.value.split('@');

	if (splitUserName.length > 1 && splitUserName[1] !== adminDomain) {
		notifyFailed(
			t('Only accounts belonging to the domain {domain} can be created.', {
				domain: adminDomain
			})
		);
		return;
	}

	const realCreate = async () => {
		userName.value = splitUserName[0];

		let currentUserName = userName.value;

		password = generatePasword();

		while (!allRule.test(password)) {
			password = generatePasword();
		}
		Loading.show();

		if (!currentUserName.endsWith(adminDomain)) {
			currentUserName = currentUserName + '@' + adminDomain;
		}

		if (terminusStore.olaresd) {
			const data = await didStore.resolve_name(currentUserName);
			if (!data) {
				Loading.hide();
				return;
			}
		} else {
			const data = await didStore.resolve_name_by_did(currentUserName);
			if (!data) {
				Loading.hide();
				return;
			}
		}

		try {
			await accountStore.create_account({
				name: userName.value,
				owner_role: newRole.value,
				password: passwordAddSort(
					password,
					terminusStore.terminusInfo.osVersion
				),
				cpu_limit: '' + cpuLimit.value,
				memory_limit: '' + memoryLimit.value + 'G'
			});

			checkAccountCreateProgress = setInterval(async () => {
				checkAccountCreate(userName.value);
			}, 4 * 1000);
		} catch (error: any) {
			console.log(error);
			Loading.hide();
			refreshUserListAsync();
		}
	};

	if (Number(cpuLimit.value) < 1 || Number(memoryLimit.value) < 3) {
		quasar
			.dialog({
				component: ReminderDialogComponent,
				componentProps: {
					title: t('Low resources allocation'),
					message: t(
						'The resources allocation is low. We recommend at least 1 CPU core and 3 GiB of RAM. Lower settings may lead to poor experience. Are you sure you want to proceed?'
					),
					cancelText: t('cancel'),
					confirmText: t('confirm')
				}
			})
			.onOk(async () => {
				await realCreate();
			})
			.onCancel(() => {
				cpuLimit.value = '1';
				memoryLimit.value = '3';
			});
		return;
	}

	await realCreate();
};
/**
 * check wait creat account state
 * @param username
 */
async function checkAccountCreate(username: string) {
	try {
		const data: AccountModifyStatus = await accountStore.get_account_status(
			username
		);

		const wizardURL = wizardActivationURL(
			data.address?.wizard,
			data.address?.wizard_local
		);
		if (data.status === AccountStatus.Created && wizardURL) {
			Loading.hide();
			refreshUserListAsync();
			const socketStore = useWebsocketManager2Store();
			socketStore.apply('usersUpdate', {
				type: 'add',
				username: username
			});
			if (checkAccountCreateProgress) {
				clearInterval(checkAccountCreateProgress);
				checkAccountCreateProgress = null;
			}

			CustomRef.value.onDialogOK();

			const message = t('user_had_been_created_message', {
				olaresID: userName.value,
				password,
				wizard: wizardURL
			});

			quasar
				.dialog({
					component: ReminderDialogComponent,
					componentProps: {
						title: t('user_had_been_created', {
							username
						}),
						message,
						useCancel: false,
						confirmText: t('copy'),
						hasBorder: true
					}
				})
				.onOk(() => {
					getApplication()
						.copyToClipboard(message.replace(/<br>/g, '\r\n'))
						.then(() => {
							notifySuccess(t('copy_successfully'));
						});
					onDialogOK();
				});
		} else if (data.status === AccountStatus.Failed) {
			Loading.hide();
			refreshUserListAsync();
			if (checkAccountCreateProgress) {
				clearInterval(checkAccountCreateProgress);
				checkAccountCreateProgress = null;
			}
			notifyFailed(
				(data as any).message || t('An error occurred while creating the user.')
			);
			CustomRef.value.onDialogCancel();
		}
	} catch (e: any) {
		Loading.hide();
		refreshUserListAsync();
		if (checkAccountCreateProgress) {
			clearInterval(checkAccountCreateProgress);
			checkAccountCreateProgress = null;
		}
	}
}

const usernameRule = (val: string) => {
	if (val.length === 0) {
		return t('errors.username_is_empty');
	}
	let u = accountStore.accounts.find((item) => item.name == val);
	if (u) {
		return t('errors.username_already_registered');
	} else {
		return '';
	}
};

// const emailRule = (val: string) => {
// 	if (val.length === 0) {
// 		return t('errors.email_is_empty');
// 	}
// 	let a = accountStore.accounts.find((item) => item.email == val);
// 	if (a) {
// 		return t('errors.email_already_registered');
// 	}
// 	return '';
// };

const cpuLimitRule = (val: string) => {
	if (val.length === 0) {
		return t('errors.cpu_limit_is_empty');
	}
	let rule = /^[+-]?(\d+\.?\d*|\.\d+)$/;
	if (!rule.test(val)) {
		return t('errors.only_valid_numbers_can_be_entered');
	}
	return cpuMaxError(val);
};

const memoryLimitRule = (val: string) => {
	if (val.length === 0) {
		return t('errors.memory_limit_is_empty');
	}
	let rule = /^[+-]?(\d+\.?\d*|\.\d+)$/;
	if (!rule.test(val)) {
		return t('errors.only_valid_numbers_can_be_entered');
	}
	return memoryMaxError(val);
};

const enableCreate = computed(() => {
	return (
		canSave.value &&
		usernameRule(userName.value).length == 0 &&
		// emailRule(email.value).length == 0 &&
		cpuLimitRule(cpuLimit.value).length == 0 &&
		memoryLimitRule(memoryLimit.value).length == 0 &&
		!!newRole.value
	);
});

onUnmounted(() => {
	if (checkAccountCreateProgress) {
		clearInterval(checkAccountCreateProgress);
		checkAccountCreateProgress = null;
	}
});

const onDialogOK = () => {
	CustomRef.value.onDialogOK();
};
</script>

<style scoped lang="scss">
.cpu-core {
	text-align: right;
}
</style>
