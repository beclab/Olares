package systemaccess

// Both callers share one listener. Only the wizard needs preflight access.
const vaultSet = `apiVersion: access.olares.io/v1alpha2
kind: AppCapabilitySet
metadata: {name: vault-rpc-v1, namespace: os-app-access}
spec:
  target: {namespace: os-framework, service: vault-server, portName: server, serviceAccount: bfl-vault}
  capabilities:
    - name: rpc
      method: POST
      pathType: RegularExpression
      path: '^/server/?$'
      allowedSources:
        - {type: SystemApp, application: wizard, serviceAccount: bfl-wizard}
        - {type: SystemApp, application: olares-app, serviceAccount: system-frontend}
    - name: preflight
      method: OPTIONS
      pathType: RegularExpression
      path: '^/server/?$'
      allowedSources:
        - {type: SystemApp, application: wizard, serviceAccount: bfl-wizard}
---
apiVersion: access.olares.io/v1alpha2
kind: AppAccessPolicy
`

const DesktopVault = vaultSet + `metadata: {name: desktop-vault, namespace: os-app-access}
spec:
  desiredState: Active
  system:
    source: {namespaceType: UserSpace, application: olares-app, serviceAccount: system-frontend}
    targetRef: vault-rpc-v1
    capabilities: [rpc]
`

const WizardVault = vaultSet + `metadata: {name: wizard-vault, namespace: os-app-access}
spec:
  desiredState: Active
  system:
    source: {namespaceType: UserSpace, application: wizard, serviceAccount: bfl-wizard}
    targetRef: vault-rpc-v1
    capabilities: [rpc, preflight]
`
