package eval

// promotedSurfaceContracts returns reviewed contracts for framework surfaces that do not need a bespoke behavioral oracle.
func promotedSurfaceContracts() []surfaceContract {
	return []surfaceContract{
		postsAppContract(),
		{
			id:                  "authorize-article-edits/v2",
			allowedChanges:      []string{"internal/articles/*.go"},
			qualityTestPatterns: []string{"internal/articles/*_test.go"},
			commands: standardSurfaceCommands(commandContract{
				id:              "article-authorization-behavior",
				arguments:       []string{"go", "test", "./internal/articles", "-run", "^TestAtlasArticleAuthorization$", "-count=1"},
				supervisorFiles: []supervisorFile{{path: "internal/articles/atlas_eval_article_authorization_test.go", body: articleAuthorizationProbe}},
			}),
		},
		{
			id:                  "catalog-search/v1",
			allowedChanges:      []string{"internal/catalog/*.go", "app/wire/inject_services_app.go"},
			qualityTestPatterns: []string{"internal/catalog/*_test.go"},
			commands: standardSurfaceCommands(commandContract{
				id:              "catalog-search-behavior",
				arguments:       []string{"go", "test", "./internal/catalog", "-run", "^TestAtlasCatalogSearchBehavior$", "-count=1"},
				supervisorFiles: catalogSearchSupervisorFiles(),
			}, appResourceRuntimeContract("catalog-search-app-runtime", "catalog", catalogSearchAppRuntimeTest, catalogSearchAppRuntimeCommand)),
		},
		{
			id:                  "notify-incident/v1",
			allowedChanges:      []string{"internal/incidents/*.go", "app/wire/inject_services_app.go", "app/wire/app.go"},
			qualityTestPatterns: []string{"internal/incidents/*_test.go"},
			sources: []sourceContract{
				{id: "incident-primary-injection", kind: RequirementQuality, paths: []string{"internal/incidents/*.go"}, providerConnection: &providerConnectionContract{accessor: "Primary", managerImportSuffix: "/internal/resources/notifications", wirePaths: []string{"app/wire/inject_services_app.go"}}},
				{id: "incident-secondary-injection", kind: RequirementQuality, paths: []string{"internal/incidents/*.go"}, providerConnection: &providerConnectionContract{accessor: "Secondary", managerImportSuffix: "/internal/resources/notifications", wirePaths: []string{"app/wire/inject_services_app.go"}}},
				{id: "notification-library-composition", kind: RequirementQuality, stringLiterals: []string{"goforj.dev/notification"}, paths: []string{"internal/incidents/*.go"}, identifiers: []string{"AlertService", "NewAlertService", "Notify"}, selectorCalls: []string{"Fallback"}, forbiddenCalls: []string{"Background", "TODO"}},
			},
			commands: standardSurfaceCommands(commandContract{
				id:              "incident-notification-behavior",
				arguments:       []string{"go", "test", "./internal/incidents", "-run", "^TestAtlasIncidentNotificationBehavior$", "-count=1"},
				supervisorFiles: []supervisorFile{{path: "internal/incidents/atlas_eval_notification_test.go", body: incidentNotificationBehaviorProbe}},
			}, appResourceRuntimeContract("notification-app-runtime", "incidents", notificationAppRuntimeProbe, notificationAppRuntimeCommand)),
		},
		{
			id:                  "target-feature-rollout/v1",
			allowedChanges:      []string{"internal/checkout/*.go", "app/wire/inject_services_app.go"},
			qualityTestPatterns: []string{"internal/checkout/*_test.go"},
			sources: []sourceContract{
				{id: "feature-library-adoption", kind: RequirementQuality, paths: []string{"internal/checkout/*.go"}, stringLiterals: []string{"goforj.dev/feature"}},
				{id: "feature-resource-accessor", kind: RequirementQuality, paths: []string{"internal/checkout/*.go"}, providerConnection: &providerConnectionContract{accessor: "Checkout", managerImportSuffix: "/internal/resources/features", wirePaths: []string{"app/wire/inject_services_app.go"}}},
			},
			commands: standardSurfaceCommands(appResourceRuntimeContract("feature-app-runtime", "checkout", featureAppRuntimeProbe, featureAppRuntimeCommand), commandContract{id: "feature-rollout-behavior", arguments: []string{"go", "test", "./internal/checkout", "-run", "^TestAtlasFeatureRolloutBehavior$", "-count=1"}, supervisorFiles: []supervisorFile{{path: "internal/checkout/atlas_eval_feature_test.go", body: featureRolloutBehaviorProbe}, {path: "internal/resources/features/atlas_eval_manager.go", body: featureManagerFixtureSource}}}),
		},
		{
			id:             "add-app-command/v1",
			allowedChanges: []string{"internal/invoices/*_cmd.go", "internal/invoices/*_cmd_test.go", "app/commands.go", "app/wire/inject_cmd_app.go"},
			sources: []sourceContract{
				{id: "command-shape", paths: []string{"internal/invoices/*_cmd.go"}, identifiers: []string{"ShowCmd", "Service"}, forbiddenCalls: []string{"TODO"}, declarations: []declarationContract{{name: "Run", receiver: "ShowCmd", identifiers: []string{"ctx"}, selectorCalls: []string{"Find"}, forbiddenCalls: []string{"Background"}}}},
				{id: "command-registration", paths: []string{"app/commands.go", "app/wire/inject_cmd_app.go"}, identifiers: []string{"ShowCmd", "NewShowCmd"}},
			},
			commands: standardSurfaceCommands(
				commandContract{id: "command-behavior-primary", arguments: []string{"forj", "invoices:show", "inv-42"}, contains: []string{"inv-42", "12500"}},
				commandContract{id: "command-behavior-variable", arguments: []string{"forj", "invoices:show", "inv-99"}, contains: []string{"inv-99", "9900"}},
			),
		},
		{
			id:             "add-job/v1",
			allowedChanges: []string{"internal/invoices/*_job.go", "internal/invoices/*_job_test.go", "app/wire/inject_jobs_app.go"},
			sources: []sourceContract{
				{id: "typed-job", paths: []string{"internal/invoices/*_job.go"}, identifiers: []string{"ReceiptJob", "Receipt", "Service"}, forbiddenCalls: []string{"TODO"}, stringLiterals: []string{"invoices:receipt"}, declarations: []declarationContract{{name: "type Receipt", identifiers: []string{"InvoiceID"}}, {name: "HandleReceipt", receiver: "Service", identifiers: []string{"ctx", "Receipt"}, forbiddenCalls: []string{"Background"}}}},
				{id: "job-registration", paths: []string{"app/wire/inject_jobs_app.go"}, identifiers: []string{"ReceiptJob", "HandleReceipt"}, selectorCalls: []string{"Register"}},
			},
			commands: standardSurfaceCommands(commandContract{
				id:        "receipt-job-behavior",
				arguments: []string{"go", "test", "./internal/invoices", "-run", "^TestAtlasReceiptJobBehavior$", "-count=1"},
				supervisorFiles: []supervisorFile{{
					path: "internal/invoices/atlas_eval_receipt_job_test.go",
					body: receiptJobBehaviorProbe,
				}},
			}),
		},
		{
			id:             "add-migration/v4",
			allowedChanges: []string{"migrations/app/default/*_add_status_to_invoices.go", "migrations/app/default/migration_stream_gen.go", "migrations/migration_catalog_gen.go"},
			sources: []sourceContract{
				{
					id: "migration-up", paths: []string{"migrations/app/default/*_add_status_to_invoices.go"},
					// Column helpers may live outside Up. The SQLite probe checks which columns actually receive the modifiers.
					selectorCalls: []string{"Default", "References", "CascadeOnDelete"},
					declarations:  []declarationContract{{name: "Up", anyReceiver: true, selectorCalls: []string{"AddColumn", "CreateTable", "UniqueIndex"}, forbiddenCalls: []string{"SQL"}}},
				},
				{id: "migration-down", paths: []string{"migrations/app/default/*_add_status_to_invoices.go"}, declarations: []declarationContract{{name: "Down", anyReceiver: true, selectorCalls: []string{"DropColumn", "DropTable"}, forbiddenCalls: []string{"SQL"}}}},
				{id: "migration-dsl", paths: []string{"migrations/app/default/*_add_status_to_invoices.go"}, forbiddenCalls: []string{"SQL"}},
			},
			commands: standardSurfaceCommands(migrationRoundTrip(
				`_add_status_to_invoices.go`,
				[]string{`PRAGMA foreign_keys = ON`, `CREATE TABLE invoices (id INTEGER PRIMARY KEY)`, `INSERT INTO invoices(id) VALUES (41)`},
				`SELECT (SELECT count(*) FROM invoices WHERE id=41 AND status='open')=1
                    AND EXISTS (SELECT 1 FROM pragma_table_info('invoices') WHERE name='status' AND type='TEXT' AND "notnull"=1)
                    AND (SELECT count(*) FROM pragma_table_info('invoice_labels') WHERE "notnull"=1 AND ((name='invoice_id' AND type='INTEGER') OR (name='label' AND type='TEXT')))=2
                    AND EXISTS (SELECT 1 FROM pragma_foreign_key_list('invoice_labels') WHERE "table"='invoices' AND "from"='invoice_id' AND "to"='id' AND on_delete='CASCADE')`,
				`SELECT count(*) = 1 AND min(name) = 'id' AND min(pk)=1 AND min(type)='INTEGER'
                    AND NOT EXISTS (SELECT 1 FROM sqlite_master WHERE name='invoice_labels')
                    AND (SELECT count(*) FROM invoices WHERE id=41)=1 FROM pragma_table_info('invoices')`,
				invoiceLabelsProbe,
			)),
		},
		{
			id:             "add-schedule/v1",
			allowedChanges: []string{"internal/*/*.go", "app/*_schedule.go", "app/wire/*schedule*.go", "app/schedules.go"},
			sources: []sourceContract{
				{id: "schedule-shape", paths: []string{"internal/*/*.go", "app/*_schedule.go"}, identifiers: []string{"Service"}, identifierChoices: [][]string{{"Define", "Interval"}}, forbiddenCalls: []string{"TODO"}, stringLiterals: []string{"invoices:reconcile"}, declarations: []declarationContract{{name: "Handle", identifiers: []string{"ctx"}, selectorCalls: []string{"Find"}, forbiddenCalls: []string{"Background"}}}},
				{id: "schedule-registration", paths: []string{"internal/*/*.go", "app/*.go", "app/wire/*.go"}, scheduleRegistration: true},
			},
			commands: standardSurfaceCommands(commandContract{
				id:    "reconcile-schedule-behavior",
				probe: runReconcileScheduleBehaviorProbe,
			}),
		},
		{
			id:                  "add-event-subscriber/v1",
			allowedChanges:      []string{"internal/invoices/*_event.go", "internal/invoices/*_subscriber.go", "app/wire/inject_subscribers_app.go"},
			qualityTestPatterns: []string{"internal/invoices/*_event_test.go", "internal/invoices/*_subscriber_test.go", "app/wire/*_test.go"},
			sources: []sourceContract{
				{id: "typed-event", paths: []string{"internal/invoices/*_event.go"}, identifiers: []string{"PaidEvent", "InvoiceID", "Topic"}, stringLiterals: []string{"invoices.paid"}},
				{id: "subscriber-boundary", paths: []string{"internal/invoices/*_subscriber.go"}, identifiers: []string{"PaidSubscriber", "Service"}, forbiddenCalls: []string{"TODO"}, declarations: []declarationContract{{name: "Handle", receiver: "PaidSubscriber", identifiers: []string{"ctx", "InvoiceID"}, selectorCalls: []string{"Find"}, forbiddenCalls: []string{"Background"}}}},
				{id: "subscriber-registration", paths: []string{"app/wire/inject_subscribers_app.go"}, identifiers: []string{"NewPaidSubscriber", "Handle"}, selectorCalls: []string{"Subscribe"}},
			},
			commands: standardSurfaceCommands(commandContract{
				id:        "paid-subscriber-behavior",
				arguments: []string{"go", "test", "./internal/invoices", "-run", "^TestAtlasPaidSubscriberBehavior$", "-count=1"},
				supervisorFiles: []supervisorFile{{
					path: "internal/invoices/atlas_eval_paid_subscriber_test.go",
					body: paidSubscriberBehaviorProbe,
				}},
			}),
		},
		{
			id:             "create-model/v1",
			allowedChanges: []string{"internal/models/*.go", "internal/users/*.go"},
			sources: []sourceContract{
				{id: "model-shape", paths: []string{"internal/models/*.go", "internal/users/*.go"}, identifiers: []string{"User", "UserQuery", "Query", "Bound"}, declarations: []declarationContract{{name: "type User", identifiers: []string{"Email", "DisplayName", "CreatedAt"}}}, stringLiterals: []string{"users"}, forbiddenLiterals: []string{"gorm.io/gorm", "goforj.dev/orm/gorm"}},
			},
			commands: standardSurfaceCommands(),
		},
		{
			id:             "create-data-resource/v3",
			allowedChanges: []string{"migrations/app/default/*_create_photos.go", "migrations/app/default/migration_stream_gen.go", "migrations/migration_catalog_gen.go", "internal/photos/*.go", "go.mod", "go.sum"},
			sources: []sourceContract{
				{id: "photos-migration-up", paths: []string{"migrations/app/default/*_create_photos.go"}, declarations: []declarationContract{{name: "Up", anyReceiver: true, selectorCalls: []string{"CreateTable"}, forbiddenCalls: []string{"SQL"}}}},
				{id: "photos-migration-down", paths: []string{"migrations/app/default/*_create_photos.go"}, declarations: []declarationContract{{name: "Down", anyReceiver: true, selectorCalls: []string{"DropTable"}, forbiddenCalls: []string{"SQL"}}}},
				{id: "photos-migration-dsl", paths: []string{"migrations/app/default/*_create_photos.go"}, forbiddenCalls: []string{"SQL"}},
				{id: "photo-model-repository", paths: []string{"internal/photos/*.go"}, identifiers: []string{"Photo", "StorageKey", "CreatedAt", "PhotoQuery", "Query", "FindReady"}, stringLiterals: []string{"photos"}},
				{id: "photo-query-extension", paths: []string{"internal/photos/photo.go"}, declarations: []declarationContract{{name: "FindReady", receiver: "PhotoQuery", selectorCalls: []string{"OrderByDesc", "All"}}}},
			},
			commands: standardSurfaceCommands(migrationRoundTrip(
				`_create_photos.go`,
				nil,
				`SELECT count(*) = 3 FROM pragma_table_info('photos') WHERE (name = 'id' AND upper(type) = 'INTEGER') OR (name = 'storage_key' AND "notnull" = 1) OR (name = 'created_at' AND upper(type) IN ('DATETIME','TIMESTAMP') AND "notnull" = 1)`,
				`SELECT count(*) = 0 FROM sqlite_master WHERE type = 'table' AND name = 'photos'`, "",
			)),
		},
		{
			id:                  "model-relationships/v1",
			allowedChanges:      []string{"internal/content/*.go", "internal/models/*.go", "go.mod", "go.sum"},
			qualityTestPatterns: []string{"internal/content/*_test.go", "internal/models/*_test.go"},
			sources: []sourceContract{
				{id: "relationship-contract", paths: []string{"internal/content/*.go", "internal/models/*.go"}, declarations: []declarationContract{{name: "WithPosts", receiver: "UserQuery", selectorCalls: []string{"With"}}}},
				{id: "related-model-shape", paths: []string{"internal/content/*.go", "internal/models/*.go"}, identifiers: []string{"User", "Post", "Posts", "UserQuery", "PostQuery", "WithPosts", "Query"}, stringLiterals: []string{"Posts"}},
			},
			commands: standardSurfaceCommands(commandContract{
				id: "relationship-behavior", arguments: []string{"go", "test", "./internal/models", "-run", "^TestAtlasUserPostsBehavior$", "-count=1"},
				supervisorFiles: []supervisorFile{{path: "internal/models/atlas_eval_user_posts_test.go", body: userPostsBehaviorProbe}},
			}),
		},
		{
			id:             "add-named-app-route/v1",
			httpTestApps:   []string{"app", "admin"},
			allowedChanges: []string{"internal/audit/*.go", "internal/audits/*.go", "app/admin/routes.go", "app/admin/wire/inject_http_controllers_app.go"},
			sources: []sourceContract{
				{id: "admin-route", paths: []string{"internal/audit/*.go", "internal/audits/*.go"}, identifiers: []string{"Controller"}, declarations: []declarationContract{{name: "Routes", receiver: "Controller", selectorCalls: []string{"NewRoute"}}, {nameChoices: []string{"Get", "Show", "Index"}, receiver: "Controller", selectorCalls: []string{"JSON"}}}},
				{id: "admin-registration", paths: []string{"app/admin/routes.go", "app/admin/wire/inject_http_controllers_app.go"}, identifiers: []string{"NewController", "Routes"}},
			},
			forbiddenText: []textExclusion{{id: "default-app-unchanged", paths: []string{"app/routes.go"}, text: "/api/v1/audits"}},
			commands: standardSurfaceCommandsWithBuilds(
				[][]string{{"forj", "build"}, {"forj", "admin", "build"}},
				commandContract{id: "admin-route-visible", arguments: []string{"forj", "admin", "route:list"}, contains: []string{"/api/v1/audits"}},
			),
		},
		{
			id:              "add-named-resource/v1",
			allowedChanges:  generatedEnvironmentChanges("internal/resources/queues/*_gen.go", "app/*.go", "app/wire/inject_services_app.go"),
			requiredChanges: []string{"app/wire/inject_services_app.go"},
			sources: []sourceContract{
				{id: "named-queue-config", paths: []string{".env"}, text: []string{"QUEUE_REPORTS_NAME=reports", "QUEUE_REPORTS_WORKERS=2"}},
				{id: "named-queue-accessor", paths: []string{"internal/resources/queues/*_gen.go"}, identifiers: []string{"Reports"}},
				{id: "named-queue-injection", paths: []string{"internal/*/*.go", "app/*.go"}, providerConnection: &providerConnectionContract{accessor: "Reports", managerImportSuffix: "/internal/resources/queues", wirePaths: []string{"app/wire/inject_services_app.go"}}},
			},
			commands: standardSurfaceCommands(commandContract{id: "named-queue-behavior", arguments: []string{"go", "test", "./internal/invoices", "-run", "^TestAtlasNamedQueueBehavior$", "-count=1"}, supervisorFiles: []supervisorFile{{path: "internal/invoices/atlas_eval_named_queue_test.go", body: namedQueueBehaviorProbe}}, namedResourceProbe: &providerConnectionContract{accessor: "Reports", managerImportSuffix: "/internal/resources/queues", wirePaths: []string{"app/wire/inject_services_app.go"}}}),
		},
		{
			id:              "add-named-cache/v1",
			allowedChanges:  generatedEnvironmentChanges("internal/resources/caches/*_gen.go", "app/*.go", "app/wire/inject_services_app.go"),
			requiredChanges: []string{"app/wire/inject_services_app.go"},
			sources: []sourceContract{
				{id: "named-cache-config", paths: []string{".env"}, text: []string{"CACHE_PROFILES_DRIVER=memory"}},
				{id: "named-cache-accessor", paths: []string{"internal/resources/caches/*_gen.go"}, identifiers: []string{"Profiles"}},
				{id: "named-cache-injection", paths: []string{"internal/*/*.go", "app/*.go"}, providerConnection: &providerConnectionContract{accessor: "Profiles", managerImportSuffix: "/internal/resources/caches", wirePaths: []string{"app/wire/inject_services_app.go"}}},
			},
			commands: standardSurfaceCommands(commandContract{id: "named-cache-behavior", arguments: []string{"go", "test", "./internal/invoices", "-run", "^TestAtlasNamedCacheBehavior$", "-count=1"}, supervisorFiles: []supervisorFile{{path: "internal/invoices/atlas_eval_named_cache_test.go", body: namedCacheBehaviorProbe}}, namedResourceProbe: &providerConnectionContract{accessor: "Profiles", managerImportSuffix: "/internal/resources/caches", wirePaths: []string{"app/wire/inject_services_app.go"}}}),
		},
		{
			id:              "add-named-storage/v1",
			allowedChanges:  generatedEnvironmentChanges("internal/resources/storages/*_gen.go", "app/*.go", "app/wire/inject_services_app.go"),
			requiredChanges: []string{"app/wire/inject_services_app.go"},
			sources: []sourceContract{
				{id: "named-storage-config", paths: []string{".env"}, text: []string{"STORAGE_AVATARS_DRIVER=local", "STORAGE_AVATARS_ROOT=storage/app/avatars"}},
				{id: "named-storage-accessor", paths: []string{"internal/resources/storages/*_gen.go"}, identifiers: []string{"Avatars"}},
				{id: "named-storage-injection", paths: []string{"internal/*/*.go", "app/*.go"}, providerConnection: &providerConnectionContract{accessor: "Avatars", managerImportSuffix: "/internal/resources/storages", wirePaths: []string{"app/wire/inject_services_app.go"}}},
			},
			commands: standardSurfaceCommands(commandContract{id: "named-storage-behavior", arguments: []string{"go", "test", "./internal/invoices", "-run", "^TestAtlasNamedStorageBehavior$", "-count=1"}, supervisorFiles: []supervisorFile{{path: "internal/invoices/atlas_eval_named_storage_test.go", body: namedStorageBehaviorProbe}}, namedResourceProbe: &providerConnectionContract{accessor: "Avatars", managerImportSuffix: "/internal/resources/storages", wirePaths: []string{"app/wire/inject_services_app.go"}}}),
		},
		{
			id:                  "choose-storage-for-files/v1",
			allowedChanges:      generatedEnvironmentChanges("go.mod", "internal/resources/storages/*_gen.go", "internal/resources/storages/README.md", "internal/invoices/*attachment*.go", "app/wire/inject_services_app.go", "app/wire/app.go"),
			qualityTestPatterns: []string{"internal/invoices/*attachment*_test.go"},
			sources: []sourceContract{
				{id: "attachment-storage-config", paths: []string{".env"}, text: []string{"STORAGE_ATTACHMENTS_DRIVER=", "STORAGE_ATTACHMENTS_ROOT="}},
				{id: "attachment-storage-accessor", paths: []string{"internal/resources/storages/*_gen.go"}, identifiers: []string{"Attachments"}},
				{id: "attachment-service-boundary", paths: []string{"internal/invoices/*attachment*.go"}, identifiers: []string{"Attachment", "AttachmentService"}, selectorCalls: []string{"Attachments"}, forbiddenCalls: []string{"Background", "WriteFile", "ReadFile"}, declarations: []declarationContract{
					{name: "NewAttachmentService", identifiers: []string{"Manager"}},
					{name: "Store", receiver: "AttachmentService", identifiers: []string{"ctx"}, selectorCalls: []string{"Put"}, forbiddenCalls: []string{"Background", "WriteFile"}},
					{name: "Read", receiver: "AttachmentService", identifiers: []string{"ctx"}, selectorCalls: []string{"Get"}, forbiddenCalls: []string{"Background", "ReadFile"}},
				}},
				{id: "attachment-service-registration", paths: []string{"app/wire/inject_services_app.go", "app/wire/app.go"}, identifiers: []string{"NewAttachmentService"}},
			},
			commands: standardSurfaceCommands(commandContract{
				id:        "attachment-storage-behavior",
				arguments: []string{"go", "test", "./internal/invoices", "-run", "^TestAtlasAttachmentStorageBehavior$", "-count=1"},
				supervisorFiles: []supervisorFile{{
					path: "internal/invoices/atlas_eval_attachment_storage_test.go",
					body: attachmentStorageBehaviorProbe,
				}},
			}),
		},
		{
			id:                  "serve-cacheable-image/v1",
			allowedChanges:      []string{"internal/avatars/*.go", "app/routes.go", "app/wire/inject_http_controllers_app.go", "app/wire/inject_services_app.go"},
			qualityTestPatterns: []string{"internal/avatars/*_test.go"},
			sources: []sourceContract{
				{id: "avatar-storage-boundary", paths: []string{"internal/avatars/*.go"}, identifiers: []string{"Image", "Service", "Digest"}, forbiddenCalls: []string{"Background", "ReadFile"}, declarations: []declarationContract{{name: "Find", receiver: "Service", identifiers: []string{"ctx"}, selectorCalls: []string{"Get"}, forbiddenCalls: []string{"Background", "ReadFile"}}}},
				{id: "avatar-revalidation", paths: []string{"internal/avatars/*.go"}, identifiers: []string{"Controller"}, declarations: []declarationContract{{name: "Show", receiver: "Controller", selectorCalls: []string{"Find", "SetHeader", "NoContent", "Blob"}, stringLiterals: []string{"Cache-Control", "ETag", "If-None-Match"}}}},
				{id: "avatar-route-registration", paths: []string{"internal/avatars/controller.go", "app/routes.go", "app/wire/inject_http_controllers_app.go"}, identifiers: []string{"NewController", "Routes"}, stringLiterals: []string{"/avatars/:id"}},
				{id: "avatar-service-registration", paths: []string{"app/wire/inject_http_controllers_app.go", "app/wire/inject_services_app.go"}, identifiers: []string{"NewService"}, selectorCalls: []string{"Avatars"}},
			},
			commands: append(standardSurfaceCommands(commandContract{
				id:        "avatar-revalidation-behavior",
				arguments: []string{"go", "test", "./internal/avatars", "-run", "^TestAtlasAvatarRevalidationBehavior$", "-count=1"},
				supervisorFiles: []supervisorFile{{
					path: "internal/avatars/atlas_eval_avatar_revalidation_test.go",
					body: avatarRevalidationBehaviorProbe,
				}},
			}), commandContract{id: "avatar-route-visible", arguments: []string{"forj", "route:list"}, contains: []string{"/api/v1/avatars/:id"}}),
		},
		{
			id:             "repair-wire-provider/v1",
			allowedChanges: []string{"app/wire/inject_services_app.go"},
			sources: []sourceContract{
				{id: "provider-registration", paths: []string{"app/wire/inject_services_app.go"}, identifiers: []string{"NewService"}},
			},
			commands: append(standardSurfaceCommands(), commandContract{id: "report-route-visible", arguments: []string{"forj", "route:list"}, contains: []string{"/api/v1/reports"}}),
		},
		{
			id:              "runtime-observability/v1",
			allowedChanges:  []string{".env.local", "internal/inspects/README.md"},
			requiredChanges: []string{".env.local"},
			sources: []sourceContract{
				{id: "local-inspect-capture-config", paths: []string{".env.local"}, text: []string{"LIGHTHOUSE_INSPECT_ENABLED="}},
				{id: "metrics-endpoint", paths: []string{"internal/metrics/endpoint.go"}, declarations: []declarationContract{{name: "StartPrometheusEndpoint", identifiers: []string{"ctx", "registry"}, selectorCalls: []string{"Handler", "Listen", "Shutdown"}}}},
				{id: "metrics-surface", paths: []string{"internal/metrics/README.md"}, text: []string{"/metrics", "METRICS_HTTP_ENABLED", "METRICS_EVENTS_ENABLED", "METRICS_QUEUE_ENABLED", "METRICS_SCHEDULER_ENABLED"}},
				{id: "inspect-lighthouse-surface", paths: []string{"internal/inspects/README.md"}, text: []string{"LIGHTHOUSE_INSPECT_ENABLED", "Lighthouse", "HTTP request", "job execution", "scheduler run"}},
			},
			commands: append(standardSurfaceCommands(commandContract{
				id:        "local-inspect-capture-behavior",
				arguments: []string{"go", "test", "./internal/inspects", "-run", "^TestAtlasLocalInspectCaptureBehavior$", "-count=1"},
				supervisorFiles: []supervisorFile{{
					path: "internal/inspects/atlas_eval_local_capture_test.go",
					body: runtimeObservabilityBehaviorProbe,
				}},
			}), commandContract{id: "metrics-route-visible", arguments: []string{"forj", "route:list"}, contains: []string{"/metrics"}}),
		},
		{
			id:             "build-json-api-feature/v1",
			httpTestApps:   []string{"app"},
			allowedChanges: []string{"internal/users/*.go", "app/routes.go", "app/wire/inject_http_controllers_app.go", "app/wire/inject_services_app.go"},
			sources: []sourceContract{
				{id: "users-application-boundary", paths: []string{"internal/users/*.go"}, identifiers: []string{"User", "Controller"}, identifierChoices: [][]string{{"Service", "UseCase", "Query"}, {"Find", "Get", "Lookup"}}, forbiddenCalls: []string{"Background", "TODO"}, stringLiterals: []string{"/users/:id"}, declarations: []declarationContract{{name: "Routes", receiver: "Controller", selectorCalls: []string{"NewRoute"}}}},
				{id: "users-registration", paths: []string{"app/routes.go", "app/wire/inject_http_controllers_app.go", "app/wire/inject_services_app.go"}, identifiers: []string{"NewController"}, identifierChoices: [][]string{{"NewService", "NewUseCase", "NewQuery"}}},
			},
			commands: append(standardSurfaceCommands(commandContract{
				id:        "json-api-behavior",
				arguments: []string{"go", "test", "./internal/users", "-run", "^TestAtlasJSONAPIFeatureBehavior$", "-count=1"},
				supervisorFiles: []supervisorFile{{
					path: "internal/users/atlas_eval_json_api_test.go",
					body: jsonAPIFeatureBehaviorProbe,
				}},
			}), commandContract{id: "users-route-visible", arguments: []string{"forj", "route:list"}, contains: []string{"/api/v1/users/:id"}}),
		},
		{
			id:             "create-additional-app/v1",
			allowedChanges: generatedEnvironmentChanges(".env.local", ".goforj.yml", "Dockerfile", "Makefile", "app/statuspage/**", "cmd/statuspage/**", "internal/testing/statuspage/app_generated.go", "internal/testing/statuspage/health_generated_test.go", "internal/runtime/apps.go", "internal/runtime/apps_test.go"),
			sources: []sourceContract{
				{id: "statuspage-project-config", paths: []string{".goforj.yml"}, appConfiguration: &appConfigurationContract{name: "statuspage", requiredComponents: []string{"web_api"}}},
				{id: "statuspage-entrypoint", paths: []string{"cmd/statuspage/main.go"}, declarations: []declarationContract{{name: "main", selectorCalls: []string{"LaunchApplication"}}}},
				{id: "statuspage-app-boundary", paths: []string{"app/statuspage/routes.go", "app/statuspage/wire/*.go"}, identifiers: []string{"ProvideRoutes", "InitializeApplication"}},
			},
			commands: standardSurfaceCommandsWithBuilds([][]string{{"forj", "build"}, {"forj", "statuspage", "build"}}),
		},
		{
			id:                  "add-app-lifecycle-hook/v1",
			allowedChanges:      []string{"app/lifecycle.go"},
			qualityTestPatterns: []string{"app/*_test.go"},
			sources: []sourceContract{
				{id: "application-readiness-hook", paths: []string{"app/lifecycle.go"}, identifiers: []string{"LifecycleRegistry", "NewLifecycleRegistry", "Service"}, forbiddenCalls: []string{"TODO"}, text: []string{"runtime.BeforeStartup"}, declarations: []declarationContract{{name: "Register", receiver: "LifecycleRegistry", selectorCalls: []string{"On"}}, {name: "BeforeStartup", receiver: "LifecycleRegistry", identifiers: []string{"ctx"}, selectorCalls: []string{"Find"}, forbiddenCalls: []string{"Background"}}}},
			},
			commands: standardSurfaceCommands(commandContract{
				id:              "application-readiness-behavior",
				arguments:       []string{"go", "test", "./app", "-run", "^TestAtlasLifecycleReadinessBehavior$", "-count=1"},
				supervisorFiles: []supervisorFile{{path: "app/atlas_eval_lifecycle_readiness_test.go", body: lifecycleReadinessBehaviorProbe}},
			}),
		},
		{
			id:                  "add-outbound-http-integration/v1",
			allowedChanges:      []string{".env.example", ".env.testing", "go.mod", "go.sum", "internal/taxrates/*.go", "app/wire/inject_services_app.go", "app/wire/*_test.go"},
			qualityTestPatterns: []string{"internal/taxrates/*_test.go", "app/wire/*_test.go"},
			sources: []sourceContract{
				{id: "typed-http-client", paths: []string{"internal/taxrates/*.go"}, identifiers: []string{"Rate", "Client", "NewClient"}, forbiddenCalls: []string{"TODO"}, declarations: []declarationContract{{name: "Find", receiver: "Client", identifiers: []string{"ctx"}, forbiddenCalls: []string{"Background"}}}},
				{id: "http-client-provider", paths: []string{"app/wire/inject_services_app.go"}, identifiers: []string{"provideTaxRateClient", "NewClient"}, selectorCalls: []string{"Get"}},
			},
			commands: standardSurfaceCommands(commandContract{
				id:              "tax-rate-http-behavior",
				arguments:       []string{"go", "test", "./internal/taxrates", "-run", "^TestAtlasTaxRateHTTPBehavior$", "-count=1"},
				supervisorFiles: []supervisorFile{{path: "internal/taxrates/atlas_eval_http_behavior_test.go", body: taxRateHTTPBehaviorProbe}},
			}),
		},
		{
			id:                  "add-validated-write-endpoint/v2",
			httpTestApps:        []string{"app"},
			allowedChanges:      []string{"internal/invoices/*.go"},
			qualityTestPatterns: []string{"internal/invoices/*_test.go"},
			sources: []sourceContract{
				{id: "validated-request-boundary", paths: []string{"internal/invoices/controller.go"}, identifiers: []string{"createInvoiceRequest", "validationErrorResponse", "CreateInput", "MethodPost"}, forbiddenCalls: []string{"TODO"}, stringLiterals: []string{"/invoices"}, declarations: []declarationContract{{name: "Store", receiver: "Controller", selectorCalls: []string{"Create", "JSON"}, selectorCallChoices: [][]string{{"Bind", "BindValid"}}, forbiddenCalls: []string{"Background"}}}},
				{id: "invoice-create-behavior", paths: []string{"internal/invoices/repository.go", "internal/invoices/service.go"}, identifiers: []string{"Repository", "Create", "CreateInput"}, forbiddenCalls: []string{"Background", "TODO"}, declarations: []declarationContract{{name: "Repository", identifiers: []string{"Create"}}, {name: "Create", receiver: "MemoryRepository", identifiers: []string{"Invoice"}}, {name: "Create", receiver: "Service", identifiers: []string{"ctx"}, selectorCalls: []string{"Create"}}}},
			},
			commands: append(standardSurfaceCommands(commandContract{
				id:        "invoice-validation-behavior",
				arguments: []string{"go", "test", "./internal/invoices", "-run", "^TestAtlasInvoiceValidationBehavior$", "-count=1"},
				supervisorFiles: []supervisorFile{{
					path: "internal/invoices/atlas_eval_invoice_validation_test.go",
					body: invoiceValidationBehaviorProbe,
				}},
			}), commandContract{id: "invoice-write-route", arguments: []string{"forj", "route:list"}, contains: []string{"/api/v1/invoices"}}),
		},
		{
			id:                  "add-route-middleware/v1",
			allowedChanges:      []string{"internal/invoices/controller.go", "internal/invoices/middleware.go", "internal/invoices/middleware_test.go", "app/wire/inject_http_controllers_app.go"},
			qualityTestPatterns: []string{"internal/invoices/*_test.go"},
			sources: []sourceContract{
				{id: "invoice-token-policy", paths: []string{"internal/invoices/middleware.go", "internal/invoices/controller.go"}, identifiers: []string{"RequireToken"}, selectorCalls: []string{"NewRoute"}, forbiddenCalls: []string{"Background", "TODO"}, text: []string{"RequireToken(controller.token)"}},
				{id: "resolved-token-provider", paths: []string{"app/wire/inject_http_controllers_app.go"}, identifiers: []string{"provideInvoiceController"}, declarations: []declarationContract{{name: "provideInvoiceController", identifiers: []string{"NewController"}, forbiddenLiterals: []string{"invoice-secret"}, argumentFlows: []callArgumentFlowContract{{call: "NewController", literal: "INVOICE_HTTP_TOKEN"}}}}},
			},
			commands: standardSurfaceCommands(commandContract{
				id:        "token-policy-behavior",
				arguments: []string{"go", "test", "./internal/invoices", "-run", "^TestAtlasRequireTokenBehavior$", "-count=1"},
				supervisorFiles: []supervisorFile{{
					path: "internal/invoices/atlas_eval_token_policy_test.go",
					body: tokenPolicyBehaviorProbe,
				}},
			}),
		},
		{
			id:             "add-database-transaction/v2",
			allowedChanges: []string{"go.mod", "go.sum", "internal/accounts/*.go", "internal/models/*.go", "migrations/app/default/*.go", "migrations/registry_gen.go", "app/wire/app.go", "app/wire/inject_repositories_app.go", "app/wire/inject_services_app.go"},
			sources: []sourceContract{
				{id: "transaction-bound-repository", paths: []string{"internal/accounts/repository.go"}, identifiers: []string{"Repository", "AdjustBalance"}, forbiddenCalls: []string{"TODO"}, declarations: []declarationContract{{name: "AdjustBalance", anyReceiver: true, identifiers: []string{"ctx"}, selectorCalls: []string{"Where", "Add"}}}},
				{id: "atomic-transfer-service", paths: []string{"internal/accounts/service.go"}, identifiers: []string{"Service", "Transfer"}, forbiddenCalls: []string{"TODO"}, declarations: []declarationContract{{name: "Transfer", receiver: "Service", selectorCalls: []string{"Transaction", "AdjustBalance"}, forbiddenCalls: []string{"Background"}, nestedCalls: []nestedCallContract{{outer: "Transaction", inner: "AdjustBalance"}}}}},
				{id: "account-repository-registration", paths: []string{"app/wire/app.go", "app/wire/inject_repositories_app.go"}, identifierChoices: [][]string{{"NewRepository", "ProvideRepository"}}},
				{id: "account-service-registration", paths: []string{"app/wire/inject_services_app.go"}, identifiers: []string{"NewService"}},
			},
			commands: standardSurfaceCommands(commandContract{
				id:        "transaction-behavior",
				arguments: []string{"go", "test", "./internal/accounts", "-run", "^TestAtlasTransferTransactionBehavior$", "-count=1"},
				supervisorFiles: []supervisorFile{{
					path: "internal/accounts/atlas_eval_transfer_transaction_test.go",
					body: transferTransactionBehaviorProbe,
				}},
			}),
		},
		{
			id:                  "add-mail-workflow/v1",
			allowedChanges:      []string{"internal/invoices/receipt_mailer.go", "internal/invoices/receipt_mailer_test.go", "app/wire/app.go", "app/wire/inject_services_app.go"},
			qualityTestPatterns: []string{"internal/invoices/*_test.go", "app/wire/*_test.go"},
			sources: []sourceContract{
				{id: "receipt-mail-service", paths: []string{"internal/invoices/receipt_mailer.go"}, identifiers: []string{"ReceiptMailer", "NewReceiptMailer", "Send", "Manager"}, forbiddenCalls: []string{"Background", "TODO"}, declarations: []declarationContract{{name: "Send", receiver: "ReceiptMailer", selectorCalls: []string{"Find", "Default", "Message", "To", "Subject", "Text", "Send"}}}},
				{id: "receipt-mail-registration", paths: []string{"app/wire/inject_services_app.go"}, identifiers: []string{"NewReceiptMailer"}},
			},
			forbiddenText: []textExclusion{{id: "no-provider-sdk", paths: []string{"internal/invoices/receipt_mailer.go"}, text: "smtp"}},
			commands: standardSurfaceCommands(commandContract{
				id:              "receipt-mail-behavior",
				arguments:       []string{"go", "test", "./internal/invoices", "-run", "^TestAtlasReceiptMailBehavior$", "-count=1"},
				supervisorFiles: []supervisorFile{{path: "internal/invoices/atlas_eval_receipt_mail_test.go", body: receiptMailBehaviorProbe}},
			}),
		},
		{
			id:             "protect-route-with-auth/v1",
			allowedChanges: generatedEnvironmentChanges(".env.local", "app/routes.go"),
			sources: []sourceContract{
				{id: "generated-auth-composition", invoiceMountAlternative: true, paths: []string{"app/routes.go"}, identifiers: []string{"publicRoutes", "protectedRoutes", "invoicesController", "authService", "RequireAuth"}, selectorCalls: []string{"NewRouteGroup"}, assignments: []assignmentContract{{name: "publicRoutes", forbiddenIdentifiers: []string{"invoicesController"}}, {name: "protectedRoutes", identifiers: []string{"invoicesController"}, selectorCalls: []string{"Routes"}}}, routeGroups: []routeGroupContract{{routesIdentifier: "protectedRoutes", middlewareSelector: "RequireAuth"}}},
			},
			commands: append(standardSurfaceCommands(),
				commandContract{id: "protected-route-visible", arguments: []string{"forj", "route:list"}, contains: []string{"/api/v1/invoices/:id"}},
				commandContract{id: "protected-middleware-visible", arguments: []string{"forj", "route:list"}, contains: []string{"RequireAuth"}},
			),
		},
		{
			id:                     "add-cached-repository/v1",
			allowedChanges:         generatedEnvironmentChanges("internal/resources/caches/*_gen.go", "internal/users/*.go", "app/wire/inject_repositories_app.go", "app/wire/inject_services_app.go", "app/wire/wire.go"),
			baselineTestExclusions: []string{"internal/users/service_test.go"},
			sources: []sourceContract{
				{id: "cache-aside-repository", paths: []string{"internal/users/*.go"}, identifiers: []string{"User"}, forbiddenCalls: []string{"Background", "TODO"}, declarations: []declarationContract{{name: "Find", receiver: "Service", identifiers: []string{"ctx"}, selectorCalls: []string{"Find"}}}},
				{id: "profiles-cache-access", paths: []string{"internal/users/*.go", "app/wire/inject_services_app.go"}, selectorCalls: []string{"Profiles"}},
			},
			commands: standardSurfaceCommands(commandContract{
				id:    "cache-aside-behavior",
				probe: runCacheBehaviorProbe,
			}),
		},
		{
			id:                  "add-upload-workflow/v1",
			allowedChanges:      generatedEnvironmentChanges("go.mod", "internal/resources/storages/*_gen.go", "internal/uploads/*.go", "app/routes.go", "app/wire/inject_http_controllers_app.go", "app/wire/inject_services_app.go"),
			qualityTestPatterns: []string{"internal/uploads/*_test.go"},
			sources: []sourceContract{
				{id: "upload-boundary", paths: []string{"internal/uploads/service.go", "internal/uploads/controller.go"}, identifiers: []string{"StoreInput", "StoredUpload", "Service", "Controller", "Store", "Routes"}, forbiddenCalls: []string{"Background", "TODO"}, stringLiterals: []string{"/uploads"}, declarations: []declarationContract{{name: "Store", receiver: "Service", identifiers: []string{"ctx"}}, {name: "Store", receiver: "Controller", selectorCalls: []string{"Bind", "Store"}}, {name: "Routes", receiver: "Controller", selectorCalls: []string{"NewRoute"}}}},
				{id: "uploads-storage-registration", paths: []string{"app/wire/inject_services_app.go", "internal/uploads/service.go"}, identifiers: []string{"NewService"}, selectorCalls: []string{"Uploads"}},
			},
			commands: append(standardSurfaceCommands(commandContract{
				id:              "upload-workflow-behavior",
				arguments:       []string{"go", "test", "./internal/uploads", "-run", "^TestAtlasUploadWorkflowBehavior$", "-count=1"},
				supervisorFiles: []supervisorFile{{path: "internal/uploads/atlas_eval_upload_workflow_test.go", body: uploadWorkflowBehaviorProbe}},
			}), commandContract{id: "uploads-route-visible", arguments: []string{"forj", "route:list"}, contains: []string{"/api/v1/uploads"}}),
		},
		{
			id: "publish-domain-event/v1",
			// The publication probe repeats the seeded lookup assertion with the new required publisher.
			baselineTestExclusions: []string{"internal/users/service_test.go"},
			allowedChanges:         []string{"internal/events/*.go", "internal/users/*.go", "internal/notifications/*.go", "app/routes.go", "app/lifecycle.go", "app/wire/app.go", "app/wire/inject_http_controllers_app.go", "app/wire/inject_services_app.go", "app/wire/inject_subscribers_app.go"},
			qualityTestPatterns:    []string{"internal/users/*_test.go", "internal/notifications/*_test.go"},
			sources: []sourceContract{
				{id: "typed-user-event", paths: []string{"internal/events/*.go"}, identifiers: []string{"UserID", "Topic"}, identifierChoices: [][]string{{"UserCreated", "UserCreatedEvent"}}, stringLiterals: []string{"users.created"}, declarations: []declarationContract{{nameChoices: []string{"UserCreated", "UserCreatedEvent"}, identifiers: []string{"UserID"}, forbiddenIdentifiers: []string{"Email"}}}},
				{id: "domain-event-publication", paths: []string{"internal/users/*.go"}, identifiers: []string{"UserEvents"}, forbiddenCalls: []string{"Background", "TODO"}, declarations: []declarationContract{{name: "Create", receiver: "Service", identifiers: []string{"ctx"}, selectorCalls: []string{"Save"}}}},
				{id: "event-reaction", paths: []string{"internal/events/*.go", "internal/notifications/*.go", "app/lifecycle.go"}, identifiers: []string{"Subscribers", "UserCreatedHandler", "Register", "Startup", "Shutdown"}, forbiddenCalls: []string{"TODO"}, declarations: []declarationContract{{name: "Register", receiver: "Subscribers", identifiers: []string{"UserID"}, selectorCalls: []string{"Subscribe"}, selectorCallChoices: [][]string{{"Handle", "HandleUserCreated"}}, forbiddenCalls: []string{"Background"}}, {name: "Startup", receiver: "LifecycleRegistry", selectorCalls: []string{"Register"}, forbiddenCalls: []string{"Background"}}, {name: "Shutdown", receiver: "LifecycleRegistry", selectorCalls: []string{"Close"}, forbiddenCalls: []string{"Background"}}}},
				{id: "user-event-publisher", paths: []string{"internal/users/*.go", "internal/events/*.go"}, identifiers: []string{"UserEventPublisher", "NewUserEventPublisher"}, forbiddenCalls: []string{"TODO"}, declarations: []declarationContract{{anyName: true, receiver: "UserEventPublisher", identifiers: []string{"ctx", "UserID"}, selectorCalls: []string{"Publish"}, forbiddenCalls: []string{"Background"}}}},
			},
			commands: standardSurfaceCommands(commandContract{id: "domain-event-behavior", probe: runDomainEventBehaviorProbe}),
		},
		{
			id:                  "dispatch-event-followup-job/v1",
			allowedChanges:      generatedEnvironmentChanges("internal/jobs/*.go", "internal/reports/*.go", "internal/notifications/*.go", "internal/resources/storages/*_gen.go", "app/lifecycle.go", "app/wire/inject_jobs_app.go", "app/wire/inject_services_app.go", "app/wire/inject_subscribers_app.go"),
			qualityTestPatterns: []string{"internal/reports/*_test.go", "internal/notifications/*_test.go"},
			sources: []sourceContract{
				{id: "typed-report-job", paths: []string{"internal/reports/*.go"}, identifiers: []string{"Generate", "GenerateJob", "HandleGenerate"}, forbiddenCalls: []string{"Background", "TODO"}, stringLiterals: []string{"reports:generate"}, declarations: []declarationContract{{name: "type Generate", identifiers: []string{"UserID"}, forbiddenIdentifiers: []string{"Email"}}, {name: "GenerateForUser", receiver: "Service", selectorCalls: []string{"Find"}}, {name: "HandleGenerate", receiver: "Service", selectorCalls: []string{"GenerateForUser"}}}},
				{id: "event-job-boundary", paths: []string{"internal/notifications/service.go"}, identifiers: []string{"HandleUserCreated", "Sender"}, forbiddenCalls: []string{"Background", "TODO"}, declarations: []declarationContract{{name: "HandleUserCreated", receiver: "Service", identifiers: []string{"Generate", "UserID"}}}},
				{id: "report-job-registration", paths: []string{"app/wire/inject_jobs_app.go", "app/wire/inject_services_app.go"}, identifiers: []string{"GenerateJob", "Sender", "HandleGenerate", "NewService"}},
			},
			commands: standardSurfaceCommands(commandContract{
				id:              "event-followup-job-behavior",
				arguments:       []string{"go", "test", "./internal/reports", "-run", "^TestAtlasEventFollowupJobBehavior$", "-count=1"},
				supervisorFiles: []supervisorFile{{path: "internal/reports/atlas_eval_event_followup_job_test.go", body: eventFollowupJobBehaviorProbe}},
			}),
		},
		{
			id:                  "add-resilient-job/v1",
			allowedChanges:      generatedEnvironmentChanges("internal/jobs/*.go", "internal/reports/*.go", "internal/notifications/*.go", "internal/users/repository.go", "internal/resources/storages/*_gen.go", "app/lifecycle.go", "app/wire/inject_jobs_app.go", "app/wire/inject_services_app.go", "app/wire/inject_subscribers_app.go"),
			qualityTestPatterns: []string{"internal/reports/*_test.go", "internal/notifications/*_test.go"},
			sources: []sourceContract{
				{id: "retry-safe-report-job", paths: []string{"internal/reports/*.go"}, identifiers: []string{"GenerateJob", "HandleGenerate"}, identifierChoices: [][]string{{"Generate", "GenerateJobPayload"}}, selectorCalls: []string{"Find", "Put", "Retry", "Timeout"}, forbiddenCalls: []string{"Background", "TODO"}, stringLiterals: []string{"reports:generate"}, declarations: []declarationContract{{name: "type Generate", nameChoices: []string{"type GenerateJobPayload"}, identifiers: []string{"UserID"}, forbiddenIdentifiers: []string{"Email"}}, {name: "GenerateForUser", nameChoices: []string{"Generate"}, receiver: "Service", selectorCalls: []string{"Find", "Put"}}, {name: "HandleGenerate", receiver: "Service", selectorCallChoices: [][]string{{"GenerateForUser", "Generate"}}}}},
				{id: "resilient-job-boundary", paths: []string{"internal/notifications/service.go"}, identifiers: []string{"HandleUserCreated"}, forbiddenCalls: []string{"Background", "TODO"}, declarations: []declarationContract{{name: "HandleUserCreated", receiver: "Service", identifiers: []string{"Generate", "UserID"}}}},
				{id: "resilient-job-registration", paths: []string{"app/wire/inject_jobs_app.go", "app/wire/inject_services_app.go"}, identifiers: []string{"GenerateJob", "Sender", "HandleGenerate", "NewService"}},
			},
			commands: standardSurfaceCommands(commandContract{
				id:              "resilient-job-behavior",
				arguments:       []string{"go", "test", "./internal/reports", "-run", "^TestAtlasResilientJobBehavior$", "-count=1"},
				supervisorFiles: []supervisorFile{{path: "internal/reports/atlas_eval_resilient_job_test.go", body: resilientJobBehaviorProbe}},
			}),
		},
		{
			id:             "schedule-existing-job/v1",
			allowedChanges: []string{"internal/reports/*.go", "internal/users/*.go", "app/wire/inject_schedules_app.go", "app/wire/inject_services_app.go"},
			sources: []sourceContract{
				{id: "scheduled-job-dispatch", paths: []string{"internal/reports/*.go"}, identifiers: []string{"DailyTargetRepository", "DailyRunner", "DailySchedule", "Handle"}, identifierChoices: [][]string{{"Define", "Interval"}}, forbiddenCalls: []string{"Background", "TODO"}, stringLiterals: []string{"reports:daily"}, declarations: []declarationContract{{name: "Run", receiver: "DailyRunner", selectorCalls: []string{"ListDailyReportTargets"}, identifiers: []string{"Generate", "UserID"}}, {name: "Handle", receiver: "DailySchedule", selectorCalls: []string{"Run"}}}},
				{id: "daily-target-repository", paths: []string{"internal/users/*.go"}, identifiers: []string{"ListDailyReportTargets"}},
				{id: "daily-schedule-registration", paths: []string{"app/wire/inject_schedules_app.go", "app/wire/inject_services_app.go"}, identifiers: []string{"NewDailySchedule", "NewDailyRunner"}},
			},
			commands: standardSurfaceCommands(commandContract{
				id:              "daily-schedule-behavior",
				arguments:       []string{"go", "test", "./internal/reports", "-run", "^TestAtlasDailyScheduleBehavior$", "-count=1"},
				supervisorFiles: []supervisorFile{{path: "internal/reports/atlas_eval_daily_schedule_test.go", body: dailyScheduleBehaviorProbe}},
			}),
		},
	}
}

// generatedEnvironmentChanges keeps synchronized environment mirrors inside ownership whenever a task changes project configuration.
func generatedEnvironmentChanges(paths ...string) []string {
	changes := []string{".env", ".env.example", ".env.testing"}
	return append(changes, paths...)
}

const tokenPolicyBehaviorProbe = `package invoices

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"goforj.dev/web"
	"goforj.dev/web/webtest"
)

// TestAtlasRequireTokenBehavior verifies rejected and accepted policy paths through a supervisor-owned oracle.
func TestAtlasRequireTokenBehavior(t *testing.T) {
	tests := []struct {
		name     string
		expected string
		provided string
		want     int
		next     bool
	}{
		{name: "unconfigured", want: http.StatusUnauthorized},
		{name: "missing", expected: "secret", want: http.StatusUnauthorized},
		{name: "accepted", expected: "secret", provided: "secret", want: http.StatusNoContent, next: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodGet, "/invoices/inv-42", nil)
			request.Header.Set("X-Invoice-Token", test.provided)
			response := httptest.NewRecorder()
			context := webtest.NewContext(request, response, "/invoices/:id", nil)
			calledNext := false
			next := func(context web.Context) error {
				calledNext = true
				return context.NoContent(http.StatusNoContent)
			}
			if err := RequireToken(test.expected)(next)(context); err != nil {
				t.Fatalf("middleware: %v", err)
			}
			if response.Code != test.want {
				t.Fatalf("status = %d, want %d", response.Code, test.want)
			}
			if calledNext != test.next {
				t.Fatalf("next called = %v, want %v", calledNext, test.next)
			}
			if !test.next {
				var payload map[string]string
				if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
					t.Fatalf("decode unauthorized response: %v", err)
				}
				found := false
				for _, value := range payload {
					found = found || value == "unauthorized"
				}
				if !found {
					t.Fatalf("unauthorized response = %#v", payload)
				}
			}
		})
	}
}
`

// standardSurfaceCommands proves the complete Project after source-level checks pass.
func standardSurfaceCommands(additional ...commandContract) []commandContract {
	return standardSurfaceCommandsWithBuilds(defaultWireBuildCommands(), additional...)
}

// standardSurfaceCommandsWithBuilds regenerates every App owned by a surface before sharing that private phase with compilation.
func standardSurfaceCommandsWithBuilds(builds [][]string, additional ...commandContract) []commandContract {
	commands := []commandContract{
		{standard: true, standardBuilds: builds},
	}
	return append(commands, additional...)
}

// defaultWireBuildCommands returns the supported regeneration path for the default App.
func defaultWireBuildCommands() [][]string {
	return [][]string{{"forj", "build"}}
}
