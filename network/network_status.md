# Network Status

Latest milestone batch note (MF-051, MF-059, MF-073, MF-074, MF-076, MF-083, MF-LOC-001, MF-LOC-002, MF-LOC-003, MF-LOC-004, MF-LOC-005, MF-LOC-006, MF-LOC-007, MF-LOC-008, MF-PRORATION-001, MF-PRORATION-002, MF-PRORATION-003, MF-ATTRIB-001, MF-ATTRIB-002, MF-PORTFOLIO-001, MF-NOTIFY-001, MF-NOTIFY-002, MF-DASHBOARD-LOG-001, MF-EXPIRY-001, MF-UPI-UPGRADE-001, MF-UPI-UPGRADE-002, MF-UPI-UPGRADE-003, MF-UPI-UPGRADE-004, MF-TRIAL-CANCEL-001, MF-CANCEL-VERIFY-001, MF-CANCEL-PROJECTION-001, MF-STATUS-LABEL-001, MF-BILLING-PRICE-001, MF-AI-HELPER-001): added provider-backed monthly plan price exposure in billing status, surfaced current paid subscription currency for settings flows, rejected unsupported paid cross-currency upgrade previews instead of letting quantity-only subscription updates imply currency switching, and exposed Leader/Helper review AI settings plus per-stage review accounting breakdowns.

| Operation                             | Status  | Evidence                                                                          |
| ------------------------------------- | ------- | --------------------------------------------------------------------------------- |
| payment.CreateSubscriptionAddon       | added   | [CreateSubscriptionAddon](../internal/license/payment/payment.go#L309)            |
| payment.CreateOrder                   | added   | [CreateOrder](../internal/license/payment/payment.go#L359)                        |
| payment.CreateSubscriptionAt          | added   | [CreateSubscriptionAt](../internal/license/payment/subscription.go#L78)           |
| payment.CancelScheduledChangesByID    | added   | [CancelScheduledChangesByID](../internal/license/payment/subscription.go#L295)    |
| api.CreateSubscription                | updated | [CreateSubscription](../internal/api/subscriptions_handler.go#L141)               |
| api.CancelSubscription                | updated | [CancelSubscription](../internal/api/subscriptions_handler.go#L299)               |
| api.GetBillingStatus                  | updated | [GetBillingStatus](../internal/api/billing_actions_handler.go#L1311)              |
| api.checkGitHubParentCommentAuthor    | updated | [checkGitHubParentCommentAuthor](../internal/api/unified_processor_v2.go#L707)    |
| api.checkBitbucketParentCommentAuthor | updated | [checkBitbucketParentCommentAuthor](../internal/api/unified_processor_v2.go#L776) |
| api.PreviewUpgrade                    | updated | [PreviewUpgrade](../internal/api/billing_actions_handler.go#L457)                 |

| api.GetCurrentSubscription | updated | [GetCurrentSubscription](../internal/api/subscriptions_handler.go#L620) |
| api.ListUserSubscriptions | updated | [ListUserSubscriptions](../internal/api/subscriptions_handler.go#L773) |
| api.parseFindingsOptions | added | [parseFindingsOptions](../internal/api/taxonomy_report_handler.go#L115) |
| api.ListOrgTaxonomyFindings | updated | [ListOrgTaxonomyFindings](../internal/api/taxonomy_report_handler.go#L244) |
| api.ListAdminTaxonomyFindings | updated | [ListAdminTaxonomyFindings](../internal/api/taxonomy_report_handler.go#L388) |
| providerinputgitea.fetchLatestReview | updated | [fetchLatestReview](../internal/provider_input/gitea/gitea_provider.go#L664) |
| providersgitea.GetMergeRequestDetails | updated | [GetMergeRequestDetails](../internal/providers/gitea/gitea_provider.go#L116) |
| providersgitea.GetMergeRequestChanges | updated | [GetMergeRequestChanges](../internal/providers/gitea/gitea_provider.go#L182) |
| providersgitea.PostComment | updated | [PostComment](../internal/providers/gitea/gitea_provider.go#L301) |
| providersgitea.postInlineViaSession | updated | [postInlineViaSession](../internal/providers/gitea/gitea_provider.go#L381) |
| providersgitea.ensureSession | updated | [ensureSession](../internal/providers/gitea/gitea_provider.go#L446) |
| providersgitea.fetchPullRequest | updated | [fetchPullRequest](../internal/providers/gitea/gitea_provider.go#L556) |
| payment.cancellationVerified | updated | [cancellationVerified](../internal/license/payment/subscription_service.go#L1029) |
| payment.verifyCancellationWithRetry | updated | [verifyCancellationWithRetry](../internal/license/payment/subscription_service.go#L1046) |
| payment.handleSubscriptionCharged | updated | [handleSubscriptionCharged](../internal/license/payment/webhook_handler.go#L530) |
| payment.resolveCancelAtPeriodEndAfterCharge | added | [resolveCancelAtPeriodEndAfterCharge](../internal/license/payment/webhook_handler.go#L738) |
| payment.handleSubscriptionCancelled | updated | [handleSubscriptionCancelled](../internal/license/payment/webhook_handler.go#L764) |
| payment.handleSubscriptionCompleted | updated | [handleSubscriptionCompleted](../internal/license/payment/webhook_handler.go#L850) |
| payment.handleSubscriptionHalted | updated | [handleSubscriptionHalted](../internal/license/payment/webhook_handler.go#L947) |
| payment.handleSubscriptionExpired | updated | [handleSubscriptionExpired](../internal/license/payment/webhook_handler.go#L2083) |
| payment.IssueSelfHostedJWTRequest | moved | [IssueSelfHostedJWTRequest](payment/fw_parse_client.go#L21) |
| payment.SendBillingNotificationEmailPlaceholder | added | [SendBillingNotificationEmailPlaceholder](payment/billing_notification_sender.go#L18) |
| jobqueue.NewWebhookHTTPClient | moved | [NewWebhookHTTPClient](jobqueue/webhook_http_client.go#L16) |
| jobqueue.NewRequest | moved | [NewRequest](jobqueue/webhook_http_client.go#L30) |
| jobqueue.Do | moved | [Do](jobqueue/webhook_http_client.go#L45) |
| providersgitea.NewHTTPClient | moved | [NewHTTPClient](providers/gitea/http_client_ops.go#L12) |
| providersgitea.NewHTTPClientWithJar | moved | [NewHTTPClientWithJar](providers/gitea/http_client_ops.go#L19) |
| providersgitea.NewRequest | moved | [NewRequest](providers/gitea/http_client_ops.go#L26) |
| providersgitea.NewRequestWithContext | moved | [NewRequestWithContext](providers/gitea/http_client_ops.go#L34) |
| providersgitea.Do | moved | [Do](providers/gitea/http_client_ops.go#L42) |
| providersgitea.FetchPatchContent | added | [FetchPatchContent](providers/gitea/http_client_ops.go#L52) |
| providersgitea.FetchAPIPage | added | [FetchAPIPage](providers/gitea/http_client_ops.go#L87) |
| providersgitea.ListRepositories (Explore repo import, via FetchAPIPage) | added | [ListRepositories](../internal/providers/gitea/repo_list.go#L41) |
| providersgitea.ListPullRequests (Explore PR sync, via FetchAPIPage) | added | [ListPullRequests](../internal/providers/gitea/pr_list.go#L60) |
| providersgithub.NewHTTPClient | moved | [NewHTTPClient](providers/github/http_client_ops.go#L11) |
| providersgithub.NewRequest | moved | [NewRequest](providers/github/http_client_ops.go#L18) |
| providersgithub.NewRequestWithContext | moved | [NewRequestWithContext](providers/github/http_client_ops.go#L26) |
| providersgithub.Do | moved | [Do](providers/github/http_client_ops.go#L34) |
| providersgitlab.NewHTTPClient | moved | [NewHTTPClient](providers/gitlab/http_client_ops.go#L14) |
| providersgitlab.NewRequest | moved | [NewRequest](providers/gitlab/http_client_ops.go#L21) |
| providersgitlab.NewRequestWithContext | moved | [NewRequestWithContext](providers/gitlab/http_client_ops.go#L29) |
| providersgitlab.Do | moved | [Do](providers/gitlab/http_client_ops.go#L37) |
| providersgitlab.ParseURL | moved | [ParseURL](providers/gitlab/http_client_ops.go#L47) |
| providersbitbucket.NewHTTPClient | moved | [NewHTTPClient](providers/bitbucket/http_client_ops.go#L13) |
| providersbitbucket.NewRequestWithContext | moved | [NewRequestWithContext](providers/bitbucket/http_client_ops.go#L20) |
| providersbitbucket.Do | moved | [Do](providers/bitbucket/http_client_ops.go#L29) |
| providersbitbucket.PostCommentAPI | added | [PostCommentAPI](providers/bitbucket/http_client_ops.go#L40) |
| providersbitbucket.FetchUserProfile | added | [FetchUserProfile](providers/bitbucket/http_client_ops.go#L56) |
| providersbitbucket.FetchUserWorkspacesPage | added | [FetchUserWorkspacesPage](providers/bitbucket/http_client_ops.go#L75) |
| providersbitbucket.FetchWorkspaceRepositoriesPage | added | [FetchWorkspaceRepositoriesPage](providers/bitbucket/http_client_ops.go#L90) |
| providersbitbucket.FetchAPIPage | added | [FetchAPIPage](providers/bitbucket/http_client_ops.go#L105) |
| providersbitbucket.ListRepositories (Explore repo import; only calls api.bitbucket.org) | added | [ListRepositories](../internal/providers/bitbucket/repo_list.go#L63) |
| providersbitbucket.ListPullRequests (Explore PR sync; only calls api.bitbucket.org) | added | [ListPullRequests](../internal/providers/bitbucket/pr_list.go#L65) |
| providersazuredevops.FetchAPIPage | added | [FetchAPIPage](providers/azuredevops/http_client_ops.go#L54) |
| providersazuredevops.ListRepositories (Explore repo import, via FetchAPIPage) | added | [ListRepositories](../internal/providers/azuredevops/list.go#L62) |
| providersazuredevops.ListPullRequests (Explore PR sync, via FetchAPIPage) | added | [ListPullRequests](../internal/providers/azuredevops/list.go#L99) |
| aiconnectors.NewHTTPClient | moved | [NewHTTPClient](aiconnectors/http_client_ops.go#L11) |
| aiconnectors.NewRequestWithContext | moved | [NewRequestWithContext](aiconnectors/http_client_ops.go#L18) |
| aiconnectors.Do | moved | [Do](aiconnectors/http_client_ops.go#L26) |
| api.GetReviewAISettings | added | [GetReviewAISettings](../internal/api/aiconnectors.go#L545) |
| api.UpsertReviewAISettings | added | [UpsertReviewAISettings](../internal/api/aiconnectors.go#L564) |
| api.getReviewAISelectionFromDatabase | added | [getReviewAISelectionFromDatabase](../internal/api/reviews_api.go#L337) |
| api.selectLeaderAIConfig | added | [selectLeaderAIConfig](../internal/api/reviews_api.go#L378) |
| api.selectHelperAIConfig | added | [selectHelperAIConfig](../internal/api/reviews_api.go#L414) |
| api.GetReviewAccounting | updated | [GetReviewAccounting](../internal/api/review_events_endpoints.go#L207) |
| providersgithub.MintAppJWT | added | [MintAppJWT](providers/github/app.go#L102) |
| providersgithub.CreateInstallationToken | added | [CreateInstallationToken](providers/github/app.go#L117) |
| providersgithub.ExchangeUserCode | added | [ExchangeUserCode](providers/github/app.go#L138) |
| providersgithub.ListUserEmails | added | [ListUserEmails](providers/github/app.go#L168) |
| providersgithub.GetAuthenticatedUser | added | [GetAuthenticatedUser](providers/github/app.go#L184) |
| providersgithub.ListUserInstallations | added | [ListUserInstallations](providers/github/app.go#L202) |
| providersgithub.ListUserInstallationRepositoryIDs | added | [ListUserInstallationRepositoryIDs](providers/github/app.go#L235) |
| providersgithub.ListInstallationRepositories | added | [ListInstallationRepositories](providers/github/app.go#L273) |
| providersgithub.DeleteInstallation | added | [DeleteInstallation](providers/github/app.go#L336) |
| providersgithub.ListOpenPulls | added | [ListOpenPulls](providers/github/app.go#L296) |
| providersgithub.GetUserByLogin | added | [GetUserByLogin](providers/github/app.go#L326) |
| hexmos.ExternalProviderSignup | added | [ExternalProviderSignup](hexmos/parse_client.go#L42) |
| hexmos.ParseAppID | added | [ParseAppID](hexmos/parse_client.go#L17) |
| appsumo.NewClient | added | [NewClient](appsumo/client.go#L31) |
| appsumo.UpdatedAtMs | added | [UpdatedAtMs](appsumo/client.go#L70) |
| appsumo.Error | added | [Error](appsumo/client.go#L109) |
| appsumo.ExchangeCode | added | [ExchangeCode](appsumo/client.go#L114) |
| appsumo.FetchOAuthLicense | added | [FetchOAuthLicense](appsumo/client.go#L138) |
| appsumo.GetLicense | added | [GetLicense](appsumo/client.go#L157) |
