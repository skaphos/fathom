# Changelog

## [0.8.0](https://github.com/skaphos/fathom/compare/v0.7.0...v0.8.0) (2027-01-02)


### ⚠ BREAKING CHANGES

* **helm:** the chart, `fathomctl` and the OLM bundle refuse clusters older than Kubernetes 1.35. Upgrade Kubernetes first; the installed release keeps running. See RELEASE.md, Minimum Kubernetes version.
* **config:** the operator exits at startup with "unknown flag" if `--webhook-cert-path`, `--webhook-cert-name` or `--webhook-cert-key` is set. They never configured a webhook. Remove them from the operator's arguments (Helm `extraArgs`) before upgrading. The matching config keys and `FATHOM_WEBHOOK_CERT_*` variables are ignored.

### Features

* **adapter:** add a Velero check ([#466](https://github.com/skaphos/fathom/issues/466)) ([a98f398](https://github.com/skaphos/fathom/commit/a98f39876d5fccc394148f7fbd45c312307ec8f2))
* **release:** attach the CRDs to the GitHub Release as crds.yaml ([#471](https://github.com/skaphos/fathom/issues/471)) ([e91b1bd](https://github.com/skaphos/fathom/commit/e91b1bd63eeff35194d70e2ed4277e961cdafbcc))


### Bug Fixes

* **adapter:** correct misleading KEDA, Istio and cert-manager results ([#473](https://github.com/skaphos/fathom/issues/473)) ([53a3ab0](https://github.com/skaphos/fathom/commit/53a3ab037a82d7553ed6c3372852b1e24031b1ec))
* **config:** remove the unused webhook flags ([#454](https://github.com/skaphos/fathom/issues/454)) ([6ed56ca](https://github.com/skaphos/fathom/commit/6ed56ca739ede2b73664593aafbc23f76a620cec))
* **config:** stop using the webhook options and deprecate their flags ([#450](https://github.com/skaphos/fathom/issues/450)) ([ba4e4cf](https://github.com/skaphos/fathom/commit/ba4e4cfa17cdc63aee2e02432e8057391d429ec0))
* **controller:** keep a run-now request pending until its run finishes ([#460](https://github.com/skaphos/fathom/issues/460)) ([db83961](https://github.com/skaphos/fathom/commit/db839615309ec94f6e3731a2f9c9b1f85f97f9cd))
* **dnscheck:** run once per spec.interval, not on every reconcile ([#479](https://github.com/skaphos/fathom/issues/479)) ([61d35cb](https://github.com/skaphos/fathom/commit/61d35cbd8c11d872f54a05f6efb8a17992cc10c4))
* **fathomctl:** count every changed result of a target in reports ([#457](https://github.com/skaphos/fathom/issues/457)) ([19f68db](https://github.com/skaphos/fathom/commit/19f68db6a4e6cc7a569eabf62bfbc3a3e8b30d2e))
* **fathomctl:** never overwrite an export and refuse to purge while a resource is held ([#475](https://github.com/skaphos/fathom/issues/475)) ([05c1e48](https://github.com/skaphos/fathom/commit/05c1e480e7c74ba489d8f1fbb0165a3d7dc6345a))
* **helm:** support Kubernetes 1.35 and later ([#456](https://github.com/skaphos/fathom/issues/456)) ([909cceb](https://github.com/skaphos/fathom/commit/909ccebd108240139b0c0b939b5b2bbe0e5bfda3))
* **rbac:** declare every permission each controller uses ([#464](https://github.com/skaphos/fathom/issues/464)) ([29bcd27](https://github.com/skaphos/fathom/commit/29bcd271cc1ad106edd0086653d0219f7f160830))
* **rbac:** remove operator write verbs no client call uses ([#434](https://github.com/skaphos/fathom/issues/434)) ([2de0fda](https://github.com/skaphos/fathom/commit/2de0fdaa91924daa811e58550a922a25cbcd5e33))
* **rbac:** trim adapter reader roles to the verbs they use ([#452](https://github.com/skaphos/fathom/issues/452)) ([fe1ece0](https://github.com/skaphos/fathom/commit/fe1ece01c0d5f58406d865e47266c317c3b5af31))


### Performance

* **adapter:** page lists in built-in declarative adapters ([#455](https://github.com/skaphos/fathom/issues/455)) ([b338560](https://github.com/skaphos/fathom/commit/b338560392964c9be0cf4faff0c229221edb419e))

## [0.7.0](https://github.com/skaphos/fathom/compare/v0.6.0...v0.7.0) (2026-12-13)


### ⚠ BREAKING CHANGES

* **api:** alpha objects of the seven kinds do not survive the upgrade; see `RELEASE.md` "v1 API migration". Land together with PR 3 in the same release train.

### Features

* **api:** promote the check kinds to a stable fathom.skaphos.io/v1 (spec 014) ([#377](https://github.com/skaphos/fathom/issues/377)) ([43aa952](https://github.com/skaphos/fathom/commit/43aa952a04c1b22bbaa16ca87df10e60ac88eedb))
* **fathomctl:** replace stored-version CRDs on upgrade and export alpha checks as v1 (spec 014) ([#378](https://github.com/skaphos/fathom/issues/378)) ([69e4252](https://github.com/skaphos/fathom/commit/69e4252d08989e699cd071ee8f5b0c6ac43aa7ba))


### Bug Fixes

* **deps:** bump Go to 1.27.5 and update dependencies for the December 2026 security release ([#411](https://github.com/skaphos/fathom/issues/411)) ([113db57](https://github.com/skaphos/fathom/commit/113db5755ee7c6881ad506f5a1e39deff0bc8aa8))

## [0.6.0](https://github.com/skaphos/fathom/compare/v0.5.1...v0.6.0) (2026-10-12)


### ⚠ BREAKING CHANGES

* **helm:** verify the ServiceMonitor's serving certificate; tolerate a DNS retry in e2e ([#368](https://github.com/skaphos/fathom/issues/368))
* **node-agent:** serve node metrics through authenticated operator ([#347](https://github.com/skaphos/fathom/issues/347))
* **api:** ClusterHealth staleness is the stalest child, not the newest ([#307](https://github.com/skaphos/fathom/issues/307))

### Features

* add runtime addon definitions ([#352](https://github.com/skaphos/fathom/issues/352)) ([2fb65fa](https://github.com/skaphos/fathom/commit/2fb65fa12182e9473c1bcef6165ac3b7f08802f8))
* **cli:** fathomctl MVP — run/ls/describe/reports/version and the run-now trigger on every kind ([#325](https://github.com/skaphos/fathom/issues/325)) ([f32f964](https://github.com/skaphos/fathom/commit/f32f964e3da3ffbec2c6028c91ad242a7c9e0b97))
* **controller:** generalize HealthCheck target mirroring ([#313](https://github.com/skaphos/fathom/issues/313)) ([45c6ea9](https://github.com/skaphos/fathom/commit/45c6ea9dbcc2bcd1702789fa2c1bfbd65c3d7e1c))
* **fathomctl:** install, upgrade, uninstall and status lifecycle verbs ([#370](https://github.com/skaphos/fathom/issues/370)) ([d3f42ef](https://github.com/skaphos/fathom/commit/d3f42efbdc42f9a2ae58248a2c7ee539b4ae7226))
* **metrics:** opt-in projection of check-resource labels onto the check gauges ([#369](https://github.com/skaphos/fathom/issues/369)) ([039a007](https://github.com/skaphos/fathom/commit/039a0073b4a823404df8ecaf3b2fe5a3d9d7871e)), closes [#279](https://github.com/skaphos/fathom/issues/279)
* **monitoring:** metric contract, sample alert rules, and Helm Prometheus/Dynatrace/Sumo Logic wiring ([#367](https://github.com/skaphos/fathom/issues/367)) ([e78547c](https://github.com/skaphos/fathom/commit/e78547ccffc51e7ab468c2549e44e33efda97e00))
* **nodecert:** scan AKS /etc/kubernetes/certs and explain all-unreadable roll-ups ([#371](https://github.com/skaphos/fathom/issues/371)) ([a6cb9f0](https://github.com/skaphos/fathom/commit/a6cb9f0ffe2f420c057763d17f1d3a7319730054))
* **nodehealth:** NodeHealthCheck CRD, reconciler, node-agent health mode, and e2e ([#206](https://github.com/skaphos/fathom/issues/206)) ([#336](https://github.com/skaphos/fathom/issues/336)) ([485660a](https://github.com/skaphos/fathom/commit/485660aa724cb70c3a8a43177bd059a2e72652ea))


### Bug Fixes

* **adapter:** gate ratio policies on contract 1.1 ([#351](https://github.com/skaphos/fathom/issues/351)) ([d24cae1](https://github.com/skaphos/fathom/commit/d24cae19b37ca52fbb29fe12d41cc7e4a02e64ab))
* **api:** ClusterHealth staleness is the stalest child, not the newest ([#307](https://github.com/skaphos/fathom/issues/307)) ([003e0d8](https://github.com/skaphos/fathom/commit/003e0d832e1c68ed9caef3d0232ba90e6ebe4a99))
* **controller:** COR-2/3/4 — persist provisioning failures, freeze verdicts, per-node coverage ([#326](https://github.com/skaphos/fathom/issues/326)) ([e06d234](https://github.com/skaphos/fathom/commit/e06d2342da88bc3566a84d84b2a4b519b75aa0cf))
* **dnscheck:** report probe-measured lookup latency, not pod lifecycle ([#355](https://github.com/skaphos/fathom/issues/355)) ([d20b61a](https://github.com/skaphos/fathom/commit/d20b61a35e58ab2d34d0218d413d445b6787bfe2))
* **helm:** verify the ServiceMonitor's serving certificate; tolerate a DNS retry in e2e ([#368](https://github.com/skaphos/fathom/issues/368)) ([e87d206](https://github.com/skaphos/fathom/commit/e87d206dd6fe0f4b5809d8cb12bfd168896fe4df))
* **node-agent:** serve node metrics through authenticated operator ([#347](https://github.com/skaphos/fathom/issues/347)) ([c3c484d](https://github.com/skaphos/fathom/commit/c3c484d4004918957ea097a9f268898c9922fa18))
* **nodecert:** SEC-1 — bind node-report authenticity to the writing identity ([#329](https://github.com/skaphos/fathom/issues/329)) ([11364f0](https://github.com/skaphos/fathom/commit/11364f05720b87a369d874118f9eb6b7f0f89c54))
* **probe:** query CNAME subjects absolutely so a search list cannot fake a record ([#310](https://github.com/skaphos/fathom/issues/310)) ([49b894e](https://github.com/skaphos/fathom/commit/49b894eb821fe98cafdc43defb3e65c653810184))
* **rbac:** scope node-agent permissions to namespaced roles ([#346](https://github.com/skaphos/fathom/issues/346)) ([91ac230](https://github.com/skaphos/fathom/commit/91ac230efb8697b77a0b74041af1570fc7bba9dc)), closes [#255](https://github.com/skaphos/fathom/issues/255) [#274](https://github.com/skaphos/fathom/issues/274)

## [0.5.1](https://github.com/skaphos/fathom/compare/v0.5.0...v0.5.1) (2026-08-10)


### Features

* **api,probe:** DNSCheck v1alpha1 contract and DNS resolution capability ([#294](https://github.com/skaphos/fathom/issues/294)) ([e1da7fe](https://github.com/skaphos/fathom/commit/e1da7fee5cb26e8a6ea860266a06060bb504a4af))
* **controller:** DNSCheckReconciler driving the probe dns mode ([#297](https://github.com/skaphos/fathom/issues/297)) ([fbcfeea](https://github.com/skaphos/fathom/commit/fbcfeeaa50002305345e57729f470fb91582fbfe))


### Bug Fixes

* **test:** deep-copy the ClusterHealth fixture per parallel subtest ([#301](https://github.com/skaphos/fathom/issues/301)) ([1695fd7](https://github.com/skaphos/fathom/commit/1695fd78807d705fc54f180ee128232912bb4722))

## [0.5.0](https://github.com/skaphos/fathom/compare/v0.4.1...v0.5.0) (2026-07-24)


### ⚠ BREAKING CHANGES

* **nodecert:** NodeCertificateCheck no longer schedules the node-agent on control-plane nodes by default. Set spec.includeControlPlaneNodes: true to scan kubeadm control-plane (apiserver/etcd/front-proxy) certificates.

### Features

* **adapter:** implement Argo CD adapter checks ([#237](https://github.com/skaphos/fathom/issues/237)) ([bc4ef2b](https://github.com/skaphos/fathom/commit/bc4ef2b7766f538636faefec2d52f530f21730f1))
* **adapter:** implement Azure Workload Identity webhook adapter checks ([#236](https://github.com/skaphos/fathom/issues/236)) ([983aae7](https://github.com/skaphos/fathom/commit/983aae7b94bf1442de4132b49b4c146cafb0f0a4))
* **adapter:** implement kube-state-metrics adapter checks ([#239](https://github.com/skaphos/fathom/issues/239)) ([cf79dbf](https://github.com/skaphos/fathom/commit/cf79dbf2f5d04ba6fd2626fd4e5c59c13e96413b))
* **adapter:** implement node-local-dns adapter checks ([#238](https://github.com/skaphos/fathom/issues/238)) ([529be7c](https://github.com/skaphos/fathom/commit/529be7ccd819bcaaf13594a136468377c4a1f7dd))
* **api:** ClusterHealth namespace allowlist/denylist precedence ([#213](https://github.com/skaphos/fathom/issues/213)) ([bf228a4](https://github.com/skaphos/fathom/commit/bf228a4e9bb86fffd5519623787d4acec7b6f5ed))
* **engine:** quorum/ratio rollup thresholds for managed-resource families ([#241](https://github.com/skaphos/fathom/issues/241)) ([3e33e65](https://github.com/skaphos/fathom/commit/3e33e6505197959848e7b477548e6373fe077bf7))
* **observability:** check result/staleness metrics, Kubernetes Events, shipped alert rules ([#154](https://github.com/skaphos/fathom/issues/154)) ([#240](https://github.com/skaphos/fathom/issues/240)) ([199bd8a](https://github.com/skaphos/fathom/commit/199bd8a007e361d0c7a2f26efafc6a7d39cc5241))
* pre-1.0 CRD validation hardening ([#152](https://github.com/skaphos/fathom/issues/152)) ([#244](https://github.com/skaphos/fathom/issues/244)) ([266461e](https://github.com/skaphos/fathom/commit/266461e9b37423b930387c2cbd43d80a01052049))
* **security:** justify and trim the operator ClusterRole, isolate the node-agent with a NetworkPolicy ([#153](https://github.com/skaphos/fathom/issues/153)) ([#245](https://github.com/skaphos/fathom/issues/245)) ([ec849ab](https://github.com/skaphos/fathom/commit/ec849ab386be093912f04fd8f26687bc6fef9b4e))


### Bug Fixes

* **controller:** fail closed when FATHOM_NAMESPACE is empty in-cluster ([#216](https://github.com/skaphos/fathom/issues/216)) ([2e98338](https://github.com/skaphos/fathom/commit/2e9833817bd24ab257310b2330861a47dbae9e94))
* **controller:** map old and new HealthCheck on update so ClusterHealth drops unselected children ([#221](https://github.com/skaphos/fathom/issues/221)) ([f6c3965](https://github.com/skaphos/fathom/commit/f6c39655d2de1e82bf80d55bf39f8bb8c3f46a6b))
* **controller:** preserve mirrored result on transient target lookup errors ([#248](https://github.com/skaphos/fathom/issues/248)) ([5b5fdbc](https://github.com/skaphos/fathom/commit/5b5fdbcb303dbc6bc9f124058b5b89dc7516d8a5)), closes [#224](https://github.com/skaphos/fathom/issues/224)
* **controller:** truncate mirrored HealthCheck summary to the schema bound ([#252](https://github.com/skaphos/fathom/issues/252)) ([b7db975](https://github.com/skaphos/fathom/commit/b7db975dff0f5226dcc28b5e6d944b65ba9499ce))
* **engine:** make NodeCertificateCheck roll-up transition-only ([#157](https://github.com/skaphos/fathom/issues/157)) ([#226](https://github.com/skaphos/fathom/issues/226)) ([b0cf69d](https://github.com/skaphos/fathom/commit/b0cf69dbace6fd0828b1d094b9d5e654d9bf29ea))
* **engine:** make verdict folds treat empty and Skipped safely ([#161](https://github.com/skaphos/fathom/issues/161), [#160](https://github.com/skaphos/fathom/issues/160)) ([#223](https://github.com/skaphos/fathom/issues/223)) ([8c4455b](https://github.com/skaphos/fathom/commit/8c4455bdcf1b9a4176c1b2d1c648e210dce638d8))
* **engine:** resolve VersionSource through the workload's policy overrides ([#172](https://github.com/skaphos/fathom/issues/172)) ([#228](https://github.com/skaphos/fathom/issues/228)) ([479cf6b](https://github.com/skaphos/fathom/commit/479cf6b08787de15a384b8e054a42d2e9eeece1a))
* **engine:** surface an error when a declarative run is truncated between families ([#253](https://github.com/skaphos/fathom/issues/253)) ([34bec4a](https://github.com/skaphos/fathom/commit/34bec4a52c2854bcd475c34a250108bc102dd4e3))
* **nodecert:** authenticate node reports, allowlist scan paths, gate control-plane scheduling ([#155](https://github.com/skaphos/fathom/issues/155)) ([#218](https://github.com/skaphos/fathom/issues/218)) ([38b7079](https://github.com/skaphos/fathom/commit/38b70798e9365ab45ea23383c9b6c5107addd4da))
* **operator:** scope manager cache to Fathom-managed objects to prevent OOM ([#219](https://github.com/skaphos/fathom/issues/219)) ([3895d04](https://github.com/skaphos/fathom/commit/3895d04cfbef9aa898625bd5be993004807359a6))
* **probe:** reap orphaned probe pods with a leader-elected sweep ([#220](https://github.com/skaphos/fathom/issues/220)) ([15c3fec](https://github.com/skaphos/fathom/commit/15c3fec528ca1a380720e20313fffda02ab22049))
* **probe:** report DNS resolution failure as Fail, not Error ([#158](https://github.com/skaphos/fathom/issues/158)) ([#225](https://github.com/skaphos/fathom/issues/225)) ([6f7fb52](https://github.com/skaphos/fathom/commit/6f7fb52568639854aff286e83375e4245c5b00f8))
* **rbac:** grant events.k8s.io so check events are actually recorded ([#243](https://github.com/skaphos/fathom/issues/243)) ([76af77f](https://github.com/skaphos/fathom/commit/76af77f70c1f45942cc3920f23cd96ef472fa2f2)), closes [#154](https://github.com/skaphos/fathom/issues/154)
* **rbac:** trim operator ClusterRole to read-only on the primary CRDs ([#217](https://github.com/skaphos/fathom/issues/217), RBAC-1) ([#254](https://github.com/skaphos/fathom/issues/254)) ([a5d926d](https://github.com/skaphos/fathom/commit/a5d926d25cb489d28c993204c2d4ff12c7abca27))
* **release:** publish the operator image as a multi-arch manifest ([#227](https://github.com/skaphos/fathom/issues/227)) ([5d5e4d9](https://github.com/skaphos/fathom/commit/5d5e4d98d158f6e43f4c7deb0e77f3c064bc86ba))

## [0.4.1](https://github.com/skaphos/fathom/compare/v0.4.0...v0.4.1) (2026-07-18)


### Bug Fixes

* automate operator↔probe/node-agent version lockstep (SKA-579) ([#142](https://github.com/skaphos/fathom/issues/142)) ([f6eb7a7](https://github.com/skaphos/fathom/commit/f6eb7a75b2c56bfe7fbda4c63295b9e836721bb0))
* **nodecert:** stop node-agent DaemonSet rollout churn and gate rollup on convergence (SKA-49, SKA-589) ([#143](https://github.com/skaphos/fathom/issues/143)) ([8a0bb44](https://github.com/skaphos/fathom/commit/8a0bb44a29b9a1ccc4e4e28ec364d2ff30e0eb4b))

## [0.4.0](https://github.com/skaphos/fathom/compare/v0.3.1...v0.4.0) (2026-07-15)


### ⚠ BREAKING CHANGES

* **api:** the ClusterHealth CRD is now cluster-scoped. Upgrading requires deleting the old CRD (which removes existing ClusterHealth objects) and recreating aggregates as cluster-scoped resources.

### Features

* **adapters:** add KEDA, VPA, descheduler, and kured adapters ([#135](https://github.com/skaphos/fathom/issues/135)) ([8a5a6f3](https://github.com/skaphos/fathom/commit/8a5a6f34bd1b084f98d954d1d89ed0e8a1a68ff0))
* **adapter:** stabilize the contract at 1.0.0 (SKA-580) ([#139](https://github.com/skaphos/fathom/issues/139)) ([b2a38a8](https://github.com/skaphos/fathom/commit/b2a38a80dd7efe76d830eb84047bb01fcc324357))
* **api:** make ClusterHealth cluster-scoped (SKA-575) ([#137](https://github.com/skaphos/fathom/issues/137)) ([e35d574](https://github.com/skaphos/fathom/commit/e35d57468e9c53b07c311226899947ee20b71c36))


### Bug Fixes

* **api:** enforce checkRef and HealthReport spec immutability (SKA-576) ([#138](https://github.com/skaphos/fathom/issues/138)) ([6ff73a8](https://github.com/skaphos/fathom/commit/6ff73a8db00bcd5a0c5b18d020d0133214f80840))
* **deps:** upgrade Go toolchain to 1.26.5 and refresh dependencies ([#133](https://github.com/skaphos/fathom/issues/133)) ([4476d38](https://github.com/skaphos/fathom/commit/4476d386653938e10c2e2891a04095675a19fecf))
* harden addon policy and absence semantics ([#136](https://github.com/skaphos/fathom/issues/136)) ([9eba01f](https://github.com/skaphos/fathom/commit/9eba01f64e934244109a51af23ca317adaae7e37))

## [0.3.1](https://github.com/skaphos/fathom/compare/v0.3.0...v0.3.1) (2026-07-06)


### Bug Fixes

* clear stale aggregate status ([49aa696](https://github.com/skaphos/fathom/commit/49aa696fbe18e4f021eb219b46ce4b72d5dfa6b4))
* **controller:** reuse health reports after status conflicts ([c65ff5f](https://github.com/skaphos/fathom/commit/c65ff5fd40f24a210d22c4d9a5daf5d6346e607b))
* **controller:** validate health report reuse ([b74578b](https://github.com/skaphos/fathom/commit/b74578ba03e4cdea251706aff15942d9ee67beee))
* **controller:** validate node reports before adoption ([7af300e](https://github.com/skaphos/fathom/commit/7af300ed55aecd087e5c249d66f324d14555efd0))
* **healthcheck:** clarify namespace aggregation contract ([9703995](https://github.com/skaphos/fathom/commit/97039958788db3f30c5b5307fa2467ebb7fb84fe))
* **olm:** own node certificate checks ([11c2407](https://github.com/skaphos/fathom/commit/11c240777ef8e7492eb6a45d202f63960e7a2f0e))
* publish node-agent release image ([8ce80d6](https://github.com/skaphos/fathom/commit/8ce80d667d11de2342d9f83504a71d800a1c903b))
* require complete fresh node cert reports ([f150d07](https://github.com/skaphos/fathom/commit/f150d07ec15cb180877164212c3627be40b7575d))

## [0.0.2](https://github.com/skaphos/fathom/compare/v0.0.1...v0.0.2) (2026-05-17)


### Features

* **adapter:** add cert-manager resource health ([f70759a](https://github.com/skaphos/fathom/commit/f70759a99f5a820d922e9a7f7430ea9eb426f550))
* **adapter:** add cert-manager system health ([8eb7e75](https://github.com/skaphos/fathom/commit/8eb7e759e77a99dd62df3c80a78fa3f56b0e4014))
* **adapter:** add coredns health ([64fc678](https://github.com/skaphos/fathom/commit/64fc67841ccbee9a19a47fb9c34275eaf1fd407b))
* **adapter:** add external-secrets health ([fd6171c](https://github.com/skaphos/fathom/commit/fd6171ca68d0ffabbf1fb0c7a565784ae8c656de))
* **adapter:** add in-process adapter registry with capability discovery ([a61e1f8](https://github.com/skaphos/fathom/commit/a61e1f85d64112d307af975742da3f875eba16eb))
* **adapter:** complete cert-manager health probes ([5632e29](https://github.com/skaphos/fathom/commit/5632e298197da4f508c1237c56ce8689a417130d))
* **adapter:** coredns dns_resolution via probe pod (SKA-308) ([bbf00c2](https://github.com/skaphos/fathom/commit/bbf00c22044845197f9cbf60a90de649945f41d9))
* **adapter:** define AddonAdapter contract and version handshake ([#14](https://github.com/skaphos/fathom/issues/14)) ([4bafbd7](https://github.com/skaphos/fathom/commit/4bafbd74cb02cd6f0975cdf71496ec13c62ffa64))
* **adapter:** dry-run cert-manager admission ([953e094](https://github.com/skaphos/fathom/commit/953e094de79a6642248579b74a316252b66179b7))
* **adapter:** harden probe-pod namespace defaulting (SKA-313) ([73cbb73](https://github.com/skaphos/fathom/commit/73cbb73716a90b7e8c7370aebd53157041972b1e))
* **adapter:** operator-level --probe-image with contract bump (SKA-312) ([86b8ca0](https://github.com/skaphos/fathom/commit/86b8ca0affae8e2cc6569898364a752ef7d06e88))
* **adapter:** wire registry into manager ([c98c268](https://github.com/skaphos/fathom/commit/c98c268604a4dafc872684785fdadcd956266fe6))
* **addoncheck:** add API and controller scaffold ([d211d69](https://github.com/skaphos/fathom/commit/d211d69b14d9d81ad9f4b85608f1df65ec2af4a0))
* **addoncheck:** persist adapter health reports ([5b509db](https://github.com/skaphos/fathom/commit/5b509db52d1c675fa59b0958bbfd30e33ec5c7ca))
* **addoncheck:** retain bounded HealthReport history (SKA-288) ([3fc6658](https://github.com/skaphos/fathom/commit/3fc66589d174a8da07a95da0df5dbb5926cc89d4))
* **api:** give HealthCheck and ClusterHealth real v1alpha1 schemas (SKA-289) ([86e8132](https://github.com/skaphos/fathom/commit/86e8132cd684ca8694f21fb96ec0b63293480431))
* **ci:** publish multi-arch probe image to GHCR (SKA-311) ([#19](https://github.com/skaphos/fathom/issues/19)) ([ae2a2cb](https://github.com/skaphos/fathom/commit/ae2a2cb94d70b10ce7e32d618e9cc1f5fcfd8f6d))
* **controller:** implement ClusterHealthReconciler body (SKA-310) ([fb10d33](https://github.com/skaphos/fathom/commit/fb10d334cbe883b1d8a3d339447e7cbfda2c8ba0))
* **controller:** implement HealthCheckReconciler body (SKA-309) ([3ac0b21](https://github.com/skaphos/fathom/commit/3ac0b21c6f2dafb7a43b7c37a8194d9c6af40c98))
* **probe:** add lightweight probe pod foundation ([62e559f](https://github.com/skaphos/fathom/commit/62e559fe4af047e00193bca266e96b634d38d64d))
* **probe:** add probe pod launcher (SKA-307) ([732d973](https://github.com/skaphos/fathom/commit/732d9733578c3d1bd667005eada01a70979bd0c0))
* scaffold Fathom operator via operator-sdk ([8b4b10c](https://github.com/skaphos/fathom/commit/8b4b10c474562ba77e0ca2807d22e51a93996fb7))


### Bug Fixes

* **addoncheck:** surface missing adapter status ([02e9f12](https://github.com/skaphos/fathom/commit/02e9f12cb52f537c3cc435d824cab61d897d3ff9))
* **app:** gate /readyz on informer cache sync ([ab90781](https://github.com/skaphos/fathom/commit/ab90781f978466496ab8009186e16ea104e1b246))
* **controller:** preserve reconcile context loggers ([f81ad3c](https://github.com/skaphos/fathom/commit/f81ad3ce683a494cf8c21845c3bb71b428d39106))
* **controller:** use bound reconcile-stub logger (SKA-298) ([9c47a7a](https://github.com/skaphos/fathom/commit/9c47a7accc5d4962a5f931c26be87f02197c1f50))
