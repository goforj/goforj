package skills

import (
	"slices"
	"strings"
	"testing"

	"goforj.dev/internal/atlas/project"
)

// TestCatalogContainsFoundationSkills covers the catalog entries outside the workflow section checks.
func TestCatalogContainsFoundationSkills(t *testing.T) {
	for _, name := range []string{
		"goforj-authorization",
		"goforj-feature-rollouts",
		"goforj-app-architecture",
		"goforj-app-registration",
		"goforj-make-commands",
		"goforj-go-package-design",
		"goforj-migrations",
		"goforj-runtime-workflows",
		"goforj-database-and-data-access",
		"goforj-observability",
		"goforj-vue-starter-kit",
		"goforj-react-starter-kit",
		"goforj-templ-htmx-starter-kit",
		"goforj-testing-and-validation",
	} {
		if _, ok := ByName(name); !ok {
			t.Fatalf("missing skill %s", name)
		}
	}
}

func TestSkillEffectivenessPhrases(t *testing.T) {
	all := ""
	for _, skill := range Catalog() {
		all += skill.Content + "\n"
	}

	for _, want := range []string{
		"cmd/app/main.go",
		"app/<name>/",
		"forj <app> make:*",
		"Java/PHP-style",
		"flat, self-contained, and portable",
		"can stand on its own",
		"File count, type count, and directory symmetry do not justify a package boundary",
		"migrations/<app>/<connection>/",
		"internal/testing/<app-name>",
		"db := testdb.New(t)",
		"ormtest.Insert(t, db, row)",
		"vary one input at a time",
		"a.ActingAs(login, password)",
		"a.Users.Create()",
		"a.DB",
		"RequireValidationError",
		"a.Jobs.AssertDispatchedOn",
		"a.Jobs.RequirePayload",
		"inject_jobs_app.go",
		"a.Jobs.Run(ctx, 0)",
		"appSubscriberSet",
		`a.Events["default"].Records()`,
		"a.Jobs.FailNext(err)",
		"a.SetFlags(",
		"RespondNext(err)",
		"RequireMessage(t, matches)",
		"a.Outbox().RequireCount(1).RequireSentTo(email)",
		"a.Notifier().RequireRecorded(message)",
		"a.Disk().RequireContent(path, want)",
		"app.NewWithClock(t, clock)",
		"session expiration, system timers and request deadlines",
		"testclock.New(start)",
		"render test projects in '/tmp'",
		"workflow-plan",
		"registration-points",
		"wire-diagnostics",
		"application-info",
		"route-list",
		"cmd/<app>/frontend",
		"templ/htmx",
		"named result struct",
		"relationship fields",
		"queries_gen.go",
		"feature-local server data",
		"does not flash a loading state",
		"304 Not Modified",
		"durable file category",
	} {
		if !strings.Contains(all, want) {
			t.Fatalf("catalog missing %q", want)
		}
	}
}

func TestWorkflowSkillQualitySections(t *testing.T) {
	for _, name := range []string{
		"goforj-add-http-route",
		"goforj-add-app-command",
		"goforj-add-job",
		"goforj-add-schedule",
		"goforj-add-event-workflow",
		"goforj-add-data-resource",
		"goforj-wire-repair",
		"goforj-debug-runtime",
		"goforj-multi-app-change",
		"goforj-validate-change",
	} {
		skill, ok := ByName(name)
		if !ok {
			t.Fatalf("missing workflow skill %s", name)
		}
		content := skill.Content
		for _, phrase := range []string{"Use this skill", "Atlas", "forj", "Verify"} {
			if !strings.Contains(content, phrase) {
				t.Errorf("%s missing %q", name, phrase)
			}
		}
		if !strings.Contains(content, "Do not") && !strings.Contains(content, "should not") {
			t.Fatalf("%s missing mistake guidance", name)
		}
	}
}

func TestRecommendedSkillsAreProjectTailored(t *testing.T) {
	names := RecommendedNames(project.Project{
		Name:        "demo",
		Components:  []string{"cli", "web-api", "jobs"},
		FrontendKit: "react",
		Apps:        []project.App{{Name: "app", Default: true}, {Name: "marketplace"}},
	})
	for _, want := range []string{"goforj-react-starter-kit", "goforj-add-http-route", "goforj-add-app-command", "goforj-add-job", "goforj-multi-app-change"} {
		if !slices.Contains(names, want) {
			t.Fatalf("recommended skills missing %s in %#v", want, names)
		}
	}
	for _, notWant := range []string{"goforj-vue-starter-kit", "goforj-add-schedule"} {
		if slices.Contains(names, notWant) {
			t.Fatalf("recommended skills should not include %s in %#v", notWant, names)
		}
	}
}

// TestRecommendedLibraryGuidance checks the advice available before a Project chooses a library.
func TestRecommendedLibraryGuidance(t *testing.T) {
	recommended := Recommended(project.Project{Name: "demo"})
	for _, tc := range []struct {
		name    string
		phrases []string
	}{
		{name: "goforj-catalog-search", phrases: []string{"lexical", "authoritative source", "forj render", "tools/search-provision/main.go", "ProvisionForApp", "Index.Wait", "Outcome.State", "KeywordField", "Segment.Text", "make:search", "independently versioned", "SearchDefinitions", "generate --search", "searches.Manager"}},
		{name: "goforj-feature-rollouts", phrases: []string{"Authorize the tenant separately", "Ordinary For scopes", "flags.Snapshot()", "fallback", "forj render", "Plain configuration"}},
		{name: "goforj-notification-delivery", phrases: []string{"mail", "events", "queue", "standard-library", "ErrOutcomeUnknown", "Fallback(primary, secondary)", "never proof", "no make:notification", "forj render"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			index := slices.IndexFunc(recommended, func(s Skill) bool { return s.Name == tc.name })
			if index < 0 {
				t.Fatal("skill unavailable before installation")
			}
			for _, phrase := range tc.phrases {
				if !strings.Contains(recommended[index].Content, phrase) {
					t.Errorf("missing %q", phrase)
				}
			}
		})
	}
}

// TestFeatureSkillsTeachTheSameWorkflow checks each skill independently because an agent may load only one.
func TestFeatureSkillsTeachTheSameWorkflow(t *testing.T) {
	for name, phrases := range map[string][]string{
		"goforj-add-http-route": {
			"call a typed service method",
			"shared switch",
			"custom request structs",
			"input.Define(func(p *renameTicket",
			"web.BindValid(ctx, renameRules)",
			"Explain any custom binding",
			"MaxLen counts Unicode code points",
			"rejects explicit null",
			"preserves all three states",
		},
		"goforj-http-handlers":     {"call a typed service method", "shared switch"},
		"goforj-go-package-design": {"Replace scaffold comments when behavior changes"},
		"goforj-migrations": {
			"Create one migration per new table by default",
			"Group tables only when they must be applied and rolled back as a unit",
			"migration type's doc comment",
			"Create parents before children in Up",
			"drop children before parents in Down",
			"grouping them alone cannot resolve the cycle",
			"forj make:migration create_teams",
			"forj make:migration create_members",
			"create_members sorts before create_teams",
			"later timestamp in its filename",
			"Never rename an applied migration",
			"Put each column on its own line",
			"s.CreateTable",
			"s.DropTable",
			"s.AddColumn",
			"s.DropColumn",
			"Reserve s.SQL",
			"forj migrate --dry-run",
		},
		"goforj-add-data-resource": {"each column on its own line", "s.CreateTable", "forj make:model posts --package posts", "db.Query[posts.Post]().All(ctx)", "inject_services_app.go"},
		"goforj-app-registration":  {"NewService(db orm.DB)", "NewController(service *Service)", "NewAddCmd(service *Service)", "appSet"},
		"goforj-add-app-command":   {"cmd.Arg(&c.Title)", "cmd.Flag(&c.DryRun)", "c.service.Add(ctx, c.Title)", "forj posts:add --help"},
	} {
		skill, ok := ByName(name)
		for _, phrase := range phrases {
			if !ok || !strings.Contains(skill.Content, phrase) {
				t.Errorf("%s missing %q", name, phrase)
			}
		}
	}
}

// TestWorkflowSkillsSupportLocalInspection keeps the first step usable in skills-only installations.
func TestWorkflowSkillsSupportLocalInspection(t *testing.T) {
	for name, local := range map[string]string{
		"goforj-add-http-route": "routes.go", "goforj-add-app-command": "commands.go", "goforj-add-data-resource": "forj resources:list", "goforj-add-event-workflow": "inject_subscribers_app.go", "goforj-add-schedule": "schedules.go", "goforj-add-job": "inject_jobs_app.go", "goforj-wire-repair": "build error", "goforj-debug-runtime": "local logs", "goforj-multi-app-change": ".goforj.yml", "goforj-validate-change": "go test ./...",
	} {
		skill, ok := ByName(name)
		if !ok || !strings.Contains(skill.Content, local) || !strings.Contains(skill.Content, "If Atlas MCP is available") {
			t.Errorf("%s lacks local guidance for %q", name, local)
		}
	}
}

// TestStarterKitReuse keeps the local entry points available to skills-only clients.
func TestStarterKitReuse(t *testing.T) {
	for _, tc := range []struct{ kit, entry, shell string }{
		{"vue", "src/router.ts", "src/App.vue"},
		{"react", "src/main.tsx", "src/App.tsx"},
	} {
		name, _ := StarterKitGuidance(tc.kit)
		kit, ok := ByName(name)
		if !ok {
			t.Fatalf("missing %s", name)
		}
		wantText := []string{tc.entry, tc.shell, "better serves the audience or task", "components.json", "src/components/ui", "src/style.css"}
		if tc.kit == "vue" {
			wantText = append(wantText, "reuse the installed kit", "SidebarMenuButton", "Vue Router", "neutral surfaces", "failed saves", "review.mjs")
		} else {
			wantText = append(wantText, "reuse the installed kit", "SidebarMenuButton", "React Router", "neutral surfaces", "failed saves", "review.mjs")
		}
		for _, want := range wantText {
			if !strings.Contains(kit.Content, want) {
				t.Errorf("%s missing %q", name, want)
			}
		}
	}
}

// TestDatabaseGuidance keeps a single installed skill sufficient to distinguish test and App databases.
func TestDatabaseGuidance(t *testing.T) {
	for _, name := range []string{"goforj-orm", "goforj-add-data-resource", "goforj-database-and-data-access", "goforj-migrations", "goforj-testing-and-validation"} {
		skill, ok := ByName(name)
		if !ok {
			t.Fatalf("missing %s", name)
		}
		for _, phrase := range []string{"Keep the App's configured database", "DB_DRIVER", "DB_SUPPORTED_DRIVERS", "DB_DATABASE", "Docker Compose", "isolated"} {
			if !strings.Contains(skill.Content, phrase) {
				t.Errorf("%s missing %q", name, phrase)
			}
		}
	}
	skill, _ := ByName("goforj-testing-and-validation")
	if !strings.Contains(skill.Content, "HTTP test helper") || strings.Contains(skill.Content, "Database tests use temporary SQLite") {
		t.Error("scope temporary SQLite databases to the generated HTTP test helper")
	}
}

// TestGoChainLayout checks the general Go skill without requiring a database.
func TestGoChainLayout(t *testing.T) {
	guide, ok := ByName("goforj-go-package-design")
	if !ok || !strings.Contains(guide.Content, GoChainLayout) {
		t.Fatal("missing general method chain guidance")
	}
	const example = `mailer := manager.Default()
    return mailer.Message().
        To(email, name).
        Subject(subject).
        Text(body).
        Send(ctx)`
	if !strings.Contains(guide.Content, example) {
		t.Fatal("mail example should separate operations and keep recipient arguments together")
	}
}

// TestCommandChainLayout keeps the examples on opposite sides of the wrapping threshold.
func TestCommandChainLayout(t *testing.T) {
	guide, _ := ByName("goforj-go-package-design")
	const short = `    cmd.Name("lantern:resolve").Summary("Resolve tickets waiting longer than seven days")`
	const wrapped = `    cmd.Name("lantern:resolve").
        Summary("Resolve tickets that have waited more than seven days for a customer response")`
	if len(short) > 100 || !strings.Contains(guide.Content, short) {
		t.Error("keep a command declaration within 100 columns inline")
	}
	if len(strings.Replace(wrapped, "\n        ", "", 1)) <= 100 || !strings.Contains(guide.Content, wrapped) {
		t.Error("wrap longer command declarations between calls")
	}
}

// TestStructLayout keeps the field mapping example available in skills-only installs.
func TestStructLayout(t *testing.T) {
	guide, ok := ByName("goforj-go-package-design")
	if !ok || !strings.Contains(guide.Content, structLayout) {
		t.Fatal("missing struct literal guidance")
	}
	const example = `p := Person{
        ID:          u.ID,
        Username:    u.Username,
        Name:        u.DisplayName,
        Role:        "customer",
        Departments: []int64{},
    }`
	if !strings.Contains(guide.Content, example) {
		t.Fatal("show copied fields and defaults on separate lines")
	}
}

// TestQueryLayout keeps the example and review instructions available in skills-only installs.
func TestQueryLayout(t *testing.T) {
	for _, name := range []string{"goforj-go-package-design", "goforj-add-data-resource", "goforj-database-and-data-access"} {
		skill, ok := ByName(name)
		if !ok || !strings.Contains(skill.Content, QueryLayout) {
			t.Errorf("%s missing query layout", name)
		}
	}
	for _, name := range []string{"goforj-validate-change", "goforj-testing-and-validation"} {
		skill, ok := ByName(name)
		if !ok || !strings.Contains(skill.Content, GoReadabilityReview) {
			t.Errorf("%s missing readability review", name)
		}
	}
	guide, _ := ByName("goforj-orm")
	for _, example := range []string{
		"func (t Ticket) Relationships(r orm.Relations) {\n    r.BelongsTo(Department{}, t.DepartmentID)\n    r.HasMany(Entry{}.TicketID)\n}",
		"forj make:model tickets --package support",
		"db.Query[Ticket]().\n    WithDepartment().\n    WithEntries().\n    ByID(ctx, id)",
		"Query[Delivery]().\n    Filter(\n        Deliveries().Sent.Eq(0),\n        Deliveries().RetryAt.Lte(now),\n    ).\n    Limit(100).\n    All(ctx)",
		"ticket, err := s.db.Query[Ticket]().ByID(ctx, id)",
		"db.RawAs[Latest](ctx, query, departmentID)",
		"db.Query[Post]().Listed().All(ctx)",
		"-- orm:queries",
		"db.Query[reports.Activity]().ByTicket(ctx)",
		"ormgen sync -native -driver sqlite -dir internal/reports",
		"internal/resources/database/orm.go",
		"goforj.dev/orm/cmd/ormgen",
		"goforj.dev/database/cmd/ormgen",
		"v0.5.0 or later",
		"From ORM v0.6.0",
		"Return query and scan errors from the transaction callback",
		"use a nested `tx.Transaction`",
		"reject policies, table routing, resolvers and shard sessions",
		"Query[Post]().\n        Titled(title).\n        Sort(Posts().ID.Desc()).\n        All(ctx)",
	} {
		if !strings.Contains(guide.Content, example) {
			t.Errorf("missing ORM example:\n%s", example)
		}
	}
}

// TestHTTPValidation keeps request definitions and their review checks available in skills-only installs.
func TestHTTPValidation(t *testing.T) {
	for _, name := range []string{"goforj-http-handlers", "goforj-add-http-route"} {
		guide, ok := ByName(name)
		if !ok || !strings.Contains(guide.Content, HTTPValidation) {
			t.Errorf("%s must cover validation of custom request structs", name)
		}
	}
	for _, name := range []string{"goforj-validate-change", "goforj-testing-and-validation"} {
		guide, ok := ByName(name)
		if !ok || !strings.Contains(guide.Content, HTTPValidationReview) {
			t.Errorf("%s must review handwritten request binding", name)
		}
	}
}

// TestScheduleGuidance keeps the generated definition and execution examples aligned.
func TestScheduleGuidance(t *testing.T) {
	guide, ok := ByName("goforj-add-schedule")
	if !ok || !strings.Contains(guide.Content, ScheduleDesign) ||
		!strings.Contains(guide.Content, `def.Name("tickets:check").EveryMinute()`) {
		t.Fatal("missing schedule definition guidance")
	}
}

// TestAuthorizationCollectionGuidance keeps the installed skill aligned with the generated Desk fixture.
func TestAuthorizationCollectionGuidance(t *testing.T) {
	skill, ok := ByName("goforj-authorization")
	if !ok {
		t.Fatal("missing authorization skill")
	}
	for _, phrase := range []string{"before search, counts, pagination and exports", "same scope for audit history", "check every target inside the write transaction", "mixed batch with an allowed item first"} {
		if !strings.Contains(skill.Content, phrase) {
			t.Fatalf("missing authorization guidance %q", phrase)
		}
	}
}

// TestPersistenceGuidance keeps offline implementation and validation skills aligned.
func TestPersistenceGuidance(t *testing.T) {
	for _, name := range []string{"goforj-orm", "goforj-database-and-data-access", "goforj-add-data-resource", "goforj-validate-change", "goforj-testing-and-validation"} {
		skill, ok := ByName(name)
		if !ok || !strings.Contains(skill.Content, DataAccessReview) {
			t.Errorf("%s lacks the data access review", name)
		}
		if strings.Contains(name, "validation") || name == "goforj-validate-change" {
			continue
		}
		if !strings.Contains(skill.Content, ModelPreparation) {
			t.Errorf("%s lacks model preparation", name)
		}
	}
}

// TestFrontendSkillSelection checks starter aliases and prevents cross-kit guidance.
func TestFrontendSkillSelection(t *testing.T) {
	for kit, component := range map[string]string{
		"vue": "goforj-shadcn-vue", "react": "goforj-shadcn-react",
		"templ": "goforj-templ-components", "templ-htmx": "goforj-templ-components",
		"templ_htmx": "goforj-templ-components", "htmx": "goforj-templ-components",
		"": "", "custom": "",
	} {
		t.Run(kit, func(t *testing.T) {
			names := RecommendedNames(project.Project{Name: "sample", FrontendKit: kit})
			for _, workflow := range frontendSkills {
				if slices.Contains(names, workflow.Name) != (component != "") {
					t.Errorf("unexpected selection for %q: %s", kit, workflow.Name)
				}
			}
			for _, candidate := range componentSkills {
				if slices.Contains(names, candidate.Name) != (candidate.Name == component) {
					t.Errorf("unexpected component for %q: %s", kit, candidate.Name)
				}
			}
		})
	}
}
