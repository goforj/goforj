<template>
  <div class="inspector">
    <header class="inspector-heading">
      <h1 class="workspace-heading">{{ inspectTitle }}</h1>
      <RefreshButton variant="outline" :refreshing="refreshing" :on-click="refresh" />
    </header>
    <p v-if="listError || detailError" class="runtime-notice" role="alert">{{ listError || detailError }} <button class="underline" @click="refresh">Retry</button></p>
    <div class="inspector-grid">
      <section class="inspect-browser" aria-label="Browse inspects">
        <div class="inspect-filters">
          <div class="grid gap-2.5">
            <div class="relative">
              <Search class="pointer-events-none absolute left-3 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-muted" />
              <Input
                ref="searchInputRef"
                :aria-label="searchPlaceholder"
                v-model="query"
                :placeholder="searchPlaceholder"
                class="h-9 pl-9 pr-11 text-[13px] shadow-none"
              />
              <span
                class="pointer-events-none absolute right-2.5 top-1/2 inline-flex h-5 min-w-5 -translate-y-1/2 items-center justify-center rounded-md border border-border/60 bg-background/70 px-1.5 text-[11px] font-medium text-muted"
              >
                /
              </span>
            </div>
            <FormField v-if="showSourceFilter" label="Source">
              <Select v-model="sourceFilterModel">
                <SelectTrigger aria-label="Source" class="w-full">
                  <SelectValue placeholder="All sources" />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem :value="allSelectValue">All sources</SelectItem>
                  <SelectItem v-for="source in sourceOptions" :key="source" :value="source">
                    {{ source }}
                  </SelectItem>
                </SelectContent>
              </Select>
            </FormField>
            <div class="grid gap-2.5 sm:grid-cols-2">
              <FormField label="Status">
                <Select v-model="statusFilterModel">
                  <SelectTrigger aria-label="Status" class="w-full">
                    <SelectValue placeholder="All statuses" />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectItem :value="allStatusValue">All statuses</SelectItem>
                    <SelectItem v-for="status in statusOptions" :key="status" :value="status">
                      {{ status }}
                    </SelectItem>
                  </SelectContent>
                </Select>
              </FormField>
              <FormField label="Window">
                <Select v-model="timeWindowModel">
                  <SelectTrigger aria-label="Time window" class="w-full">
                    <SelectValue placeholder="Any time" />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectItem :value="allTimeValue">Any time</SelectItem>
                    <SelectItem value="5m">Last 5m</SelectItem>
                    <SelectItem value="15m">Last 15m</SelectItem>
                    <SelectItem value="1h">Last 1h</SelectItem>
                    <SelectItem value="6h">Last 6h</SelectItem>
                    <SelectItem value="24h">Last 24h</SelectItem>
                  </SelectContent>
                </Select>
              </FormField>
            </div>
            <FormField v-if="inspectSource === 'jobs' && (queueOptions.length || queueFilter)" label="Connection">
              <select class="runtime-select" v-model="queueFilter" aria-label="Filter by queue connection">
                <option value="">All connections</option>
                <option v-for="option in queueOptions" :key="option" :value="option">{{ option }}</option>
              </select>
            </FormField>
            <div v-if="hasHistoryScope" class="space-y-1 break-all text-xs" aria-label="Execution filters">
              <p v-if="historyScope.agent">Agent · {{ historyScope.agent }}</p>
              <p v-if="historyScope.queue">Queue · {{ historyScope.queue }}</p>
              <p v-if="historyScope.execution">Name · {{ historyScope.execution }}</p>
            </div>
            <div class="flex items-center justify-between gap-2 text-xs text-muted">
              <label for="internal-inspects">{{ inspectSource === "http" ? "Include internal requests" : "Include internal inspects" }}</label>
              <Switch id="internal-inspects" v-model="showInternal" />
            </div>
          </div>
        </div>

        <div class="inspect-list-toolbar">
          <span class="font-medium text-foreground">{{ inspectCountLabel }}</span>
          <button
            v-if="hasActiveFormInputs"
            type="button"
            class="inspect-clear"
            @click="clearFormInputs"
          >
            Clear filters
          </button>
          <div class="ml-auto flex items-center gap-2 whitespace-nowrap">
            <label for="live-inspects">Auto-refresh</label>
            <Switch id="live-inspects" v-model="liveRefreshEnabled" />
          </div>
        </div>

          <div class="relative min-h-0 flex-1">
            <div
              ref="inspectListRef"
              class="inspect-list minimal-scrollbar"
              tabindex="0"
              role="listbox"
              aria-label="Inspect list"
              @keydown="handleInspectListKeydown"
              @scroll="handleInspectListScroll"
            >
              <div aria-hidden="true" class="inspect-list-labels inspect-list-grid" :class="inspectListGridColumnsClass">
                <span>{{ inspectListLeadHeader }}</span>
                <span>{{ inspectListPrimaryHeader }}</span>
                <span class="text-right">Duration</span>
                <span class="text-right">Age</span>
                <span class="text-right">Result</span>
              </div>
              <div v-if="inspectListTopSpacerHeight > 0" :style="{ height: `${inspectListTopSpacerHeight}px` }" aria-hidden="true"></div>
              <button
                v-for="inspect in visibleFilteredInspects"
                :key="inspect.trace_id"
                type="button"
                :ref="(el) => setInspectRowRef(inspect.trace_id, el)"
                role="option"
                :aria-selected="inspect.trace_id === selectedInspectId"
                class="inspect-row inspect-list-grid"
                :class="inspectListGridColumnsClass"
                :data-new="newInspectIds.has(inspect.trace_id)"
                @click="openInspect(inspect.trace_id)"
              >
                <span class="inspect-method" :class="activeInspectListSource === 'http' ? methodTextClass(inspectListLeadValue(inspect)) : ''">
                  {{ inspectListLeadValue(inspect) }}
                </span>
                <span class="truncate font-medium" :title="inspectListPrimaryValue(inspect)">
                  {{ inspectListPrimaryValue(inspect) }}
                </span>
                <span class="inspect-metric" :class="durationClass(inspect.duration_ms)">
                  {{ formatDuration(inspect.duration_ms) }}
                </span>
                <span class="inspect-metric text-muted">{{ formatTimeAgo(inspect.started_at) || "now" }}</span>
                <span
                  class="inspect-status justify-self-end"
                  :class="inspectStatusCode(inspect) ? statusPillClass(Number(inspectStatusCode(inspect))) : executionStatusClass(inspect.status)"
                >{{ inspectStatusCode(inspect) || inspect.status || "Unknown" }}</span>
              </button>
              <div v-if="filteredInspects.length === 0" class="mx-3 mt-2 rounded-2xl border border-dashed border-border/60 px-4 py-8 text-sm text-muted">
                {{ hasActiveFormInputs ? "No inspects match these filters." : "No recent inspects. New activity will appear here." }}
              </div>
              <div v-else-if="inspectListBottomSpacerHeight > 0" :style="{ height: `${inspectListBottomSpacerHeight}px` }" aria-hidden="true"></div>
            </div>
            <button
              v-if="showInspectListScrollTop"
              type="button"
              class="absolute bottom-3 right-3 inline-flex h-9 w-9 items-center justify-center rounded-full border border-border/70 bg-background/85 text-foreground shadow-lg backdrop-blur transition hover:bg-background"
              aria-label="Scroll request list to top"
              @click="scrollInspectListToTop"
            >
              <ChevronUp class="h-4 w-4" />
            </button>
            <button
              v-if="showScrollToSelectedPill"
              type="button"
              class="absolute bottom-3 left-1/2 inline-flex h-9 -translate-x-1/2 items-center gap-2 rounded-full border border-border/70 bg-background/90 px-3 text-[11px] font-medium text-foreground shadow-lg backdrop-blur transition-[opacity,transform] duration-200 hover:bg-background"
              aria-label="Scroll request list to selected inspect"
              @click="scrollInspectListToSelected"
            >
              <Workflow class="h-3.5 w-3.5" />
              Scroll to selected
            </button>
          </div>
      </section>

      <section ref="inspectDetailRef" class="inspect-detail" aria-label="Inspect detail" tabindex="-1">
        <template v-if="selectedInspectRecord">
          <header class="inspect-detail-header">
            <div class="inspect-detail-title">
              <span v-if="requestExchange?.method" class="inspect-method" :class="methodTextClass(requestExchange.method)">
                {{ requestExchange.method }}
              </span>
              <h2>{{ requestPathOnly || inspectDisplayName(selectedInspectRecord.summary) }}</h2>
              <span class="inspect-status" :class="requestStatusCode ? statusPillClass(requestStatusCode) : executionStatusClass(selectedInspectRecord.summary.status)">
                {{ requestStatusCode || selectedInspectRecord.summary.status || "running" }}
              </span>
            </div>
            <Button v-if="requestExchange" variant="outline" size="sm" class="shrink-0" @click="copyCurl">
              <Copy class="size-4" />
              Copy as cURL
            </Button>
          </header>

          <dl class="inspect-details">
            <template v-if="selectedInspectRecord.summary.source === 'jobs'">
              <div v-for="key in jobFields" :key="key">
                <dt>{{ key.replaceAll('_',' ') }}</dt>
                <dd class="break-all font-mono">{{ selectedInspectRecord.summary.labels?.[key] }}</dd>
              </div>
            </template>
            <div>
              <dt>Duration</dt>
              <dd class="font-mono" :class="durationClass(selectedInspectRecord.summary.duration_ms)">
                {{ formatDuration(selectedInspectRecord.summary.duration_ms) }}
              </dd>
            </div>
            <div>
              <dt>Started</dt>
              <dd class="font-mono" :title="formatDateTime(selectedInspectRecord.summary.started_at)">
                {{ formatTime(selectedInspectRecord.summary.started_at) }}
              </dd>
            </div>
            <div>
              <dt>{{ requestHostname ? "Host" : "Source" }}</dt>
              <dd class="font-mono">{{ requestHostname || selectedInspectRecord.summary.source || "app" }}</dd>
            </div>
            <div>
              <dt>Inspect ID</dt>
              <dd>
                <button class="inspect-copy" type="button" aria-label="Copy inspect ID" @click="copyInspectID(selectedInspectRecord.summary.trace_id)">
                  <span>{{ selectedInspectRecord.summary.trace_id }}</span><Copy class="size-3.5 shrink-0" />
                </button>
              </dd>
            </div>
            <div v-if="selectedInspectRecord.summary.otel_trace_id">
              <dt>Trace ID</dt>
              <dd>
                <button class="inspect-copy" type="button" aria-label="Copy OpenTelemetry trace ID" @click="copyInspectID(selectedInspectRecord.summary.otel_trace_id, 'Trace ID')">
                  <span>{{ selectedInspectRecord.summary.otel_trace_id }}</span><Copy class="size-3.5 shrink-0" />
                </button>
              </dd>
            </div>
            <div v-if="selectedInspectRecord.summary.span_id">
              <dt>Span ID</dt>
              <dd class="font-mono break-all">{{ selectedInspectRecord.summary.span_id }}</dd>
            </div>
          </dl>

          <Tabs v-model="activeInspectTab" class="inspect-tabs">
                <TabsList class="inspect-tabs-list" aria-label="Inspect sections">
                  <TabsTrigger value="timeline" class="inline-flex items-center gap-1.5">
                    <Workflow class="h-3.5 w-3.5" />
                    Timeline
                  </TabsTrigger>
                  <TabsTrigger v-if="showPayloadTab" value="payload" class="inline-flex items-center gap-1.5">
                    <Package class="h-3.5 w-3.5" />
                    Payload
                  </TabsTrigger>
                  <TabsTrigger v-if="showRequestTab" value="request" class="inline-flex items-center gap-1.5">
                    <ClipboardList class="h-3.5 w-3.5" />
                    Request
                  </TabsTrigger>
                  <TabsTrigger v-if="showResponseTab" value="response" class="inline-flex items-center gap-1.5">
                    <ScrollText class="h-3.5 w-3.5" />
                    Response
                  </TabsTrigger>
                </TabsList>
              <TabsContent value="timeline" class="inspect-tab-panel">
                <div class="relative">
                <div ref="timelineScrollRef" class="inspect-events minimal-scrollbar" @scroll="handleDetailScroll">
                  <TraceWorkflow :current="selectedInspectRecord.summary" :live="liveRefreshEnabled" />
                  <div class="inspect-events-heading">
                    <select v-model="eventKind" class="runtime-select max-w-44" aria-label="Filter timeline">
                      <option value="">All events</option>
                      <option value="slow">Slow SQL · ≥100 ms</option>
                      <option v-for="kind in eventKinds" :key="kind" :value="kind">{{ kind }}</option>
                    </select>
                    <h3 class="hidden xl:block">Event timeline</h3>
                    <span>{{ timelineEvents.length }} {{ timelineEvents.length === 1 ? "event" : "events" }}</span>
                  </div>
                  <div v-if="timelineEvents.length === 0" class="px-4 py-10">
                    <div class="rounded-xl border border-dashed border-border/60 bg-background/40 px-4 py-8 text-center">
                      <p class="text-sm font-medium text-foreground">No events found</p>
                      <p class="mt-1 text-[11px] text-muted">{{ eventKind ? 'No matching events. Choose All events to reset.' : 'No events recorded for this execution.' }}</p>
                    </div>
                  </div>
                  <ol v-else class="inspect-event-list">
                    <li v-for="event in timelineEvents" :key="`${event.seq}-${event.at}`" class="inspect-event">
                      <div class="inspect-event-offset" :title="formatTime(event.at)">
                        {{ formatInspectOffset(selectedInspectRecord.summary.started_at, event.at) }}
                      </div>
                      <div class="min-w-0 space-y-1">
                        <div class="pb-0.5">
                          <div class="inspect-event-heading">
                            <span
                              class="inspect-event-kind"
                              :class="eventKindPillClass(event.kind)"
                            >
                              <component :is="eventKindIcon(event.kind)" class="size-3.5" />
                              {{ event.kind }}
                            </span>
                            <Badge v-if="event.level" class="shrink-0 self-center" variant="secondary">{{ event.level }}</Badge>
                            <Badge v-if="event.status && event.status !== 'ok'" :variant="statusBadgeVariant(event.status)">{{ event.status }}</Badge>
                            <div class="inspect-event-name">
                              <p class="inspect-event-title" :title="eventHeadline(event)">{{ eventHeadline(event) }}</p>
                              <span
                                v-if="eventInlineSummary(event)"
                                class="inspect-event-summary"
                                :title="eventInlineSummary(event)"
                              >
                                {{ eventInlineSummary(event) }}
                              </span>
                            </div>
                            <span
                              v-if="eventInlineDuration(event)"
                              class="shrink-0 font-mono text-[11px]"
                              :class="eventInlineDurationClass(event)"
                            >
                              {{ eventInlineDuration(event) }}
                            </span>
                          </div>
                        </div>
                        <div
                          v-if="eventSummaryLine(event)"
                          class="text-[11px] text-muted"
                        >
                          {{ eventSummaryLine(event) }}
                        </div>
                        <div
                          v-if="eventPayloadRaw(event)"
                          class="space-y-1.5"
                        >
                          <div class="overflow-x-auto rounded-md border border-border/50 bg-background/80 px-2.5 py-1.5">
                            <div class="mb-1.5 flex flex-wrap items-center justify-between gap-2 text-[11px] text-muted">
                              <div class="flex min-w-0 items-center gap-2">
                                <Package class="h-3.5 w-3.5 shrink-0" />
                                <span class="font-medium text-foreground/90">{{ eventPayloadTitle(event) }}</span>
                                <span class="inline-flex items-center justify-center rounded-md bg-muted/60 px-1.5 py-0.5 text-[10px] text-muted">
                                  {{ eventPayloadKindLabel(event) }}
                                </span>
                                <span v-if="eventPayloadBytesLabel(event)">{{ eventPayloadBytesLabel(event) }}</span>
                                <span v-if="eventPayloadTruncated(event)">truncated</span>
                              </div>
                              <div class="flex items-center gap-2">
                                <button
                                  type="button"
                                  class="inline-flex h-6 items-center gap-1 rounded-md border border-border/50 bg-background/90 px-2 text-[11px] text-muted shadow-sm backdrop-blur transition hover:bg-background hover:text-foreground"
                                  @click="copyBody('Job payload', eventPayloadRaw(event))"
                                >
                                  <Copy class="h-3 w-3" />
                                  Copy raw
                                </button>
                                <button
                                  v-if="eventPayloadIsJSON(event)"
                                  type="button"
                                  class="inline-flex h-6 items-center gap-1 rounded-md border border-border/50 bg-background/90 px-2 text-[11px] text-muted shadow-sm backdrop-blur transition hover:bg-background hover:text-foreground"
                                  @click="copyBody('Job payload', eventPayloadPretty(event))"
                                >
                                  <Copy class="h-3 w-3" />
                                  Copy pretty
                                </button>
                              </div>
                            </div>
                            <pre class="whitespace-pre-wrap break-words text-[11px] leading-5 text-foreground/85"><code v-html="eventPayloadDisplayHTML(event)"></code></pre>
                          </div>
                        </div>
                        <div
                          v-if="eventShapePreview(event)"
                          class="space-y-1.5"
                        >
                          <div class="inspect-query group/query relative rounded-md border border-divider px-3 py-2">
                            <div
                              v-if="event.kind === 'query'"
                              class="absolute right-2 top-1 flex items-center gap-1 opacity-0 transition group-hover/query:opacity-100 focus-within:opacity-100"
                            >
                              <button
                                type="button"
                                class="inline-flex h-6 items-center gap-1 rounded-md border border-border/50 bg-background/90 px-2 text-[11px] text-muted shadow-sm backdrop-blur transition hover:bg-background hover:text-foreground"
                                @click="copyRawQuery(event)"
                              >
                                <Copy class="h-3 w-3" />
                                Raw
                              </button>
                              <button
                                type="button"
                                class="inline-flex h-6 items-center gap-1 rounded-md border border-border/50 bg-background/90 px-2 text-[11px] text-muted shadow-sm backdrop-blur transition hover:bg-background hover:text-foreground"
                                @click="copyQueryShape(event)"
                              >
                                <Copy class="h-3 w-3" />
                                Normalized
                              </button>
                            </div>
                            <pre class="whitespace-pre-wrap break-words text-[11px] leading-5 text-muted"><code v-html="eventShapePreviewHTML(event)"></code></pre>
                          </div>
                        </div>
                        <details v-if="event.kind === 'query' && readAttr(event, 'raw_sql')" class="text-xs">
                          <summary class="cursor-pointer text-chart-2">Captured SQL</summary>
                          <pre class="my-2 whitespace-pre-wrap break-all">{{ readAttr(event, 'raw_sql') }}</pre>
                        </details>
                        <details v-if="stackText(event)" class="text-xs">
                          <summary class="cursor-pointer text-chart-2">Stack trace</summary>
                          <div v-for="(line,index) in stackText(event).split('\n')" :key="index" class="flex items-center gap-2 py-1">
                            <code class="break-all">{{ line }}</code>
                            <EditorDropdown v-if="frame(line)" v-bind="frame(line)" compact label="Open frame" />
                          </div>
                        </details>
                        <div v-if="showEventExtraFields(event)" class="rounded-lg border border-border/50 bg-background/60 px-2.5 py-1.5">
                          <div
                            v-if="isSingleErrorField(event)"
                            class="text-xs leading-5 text-destructive"
                            :title="singleErrorFieldValue(event)"
                          >
                            {{ singleErrorFieldValue(event) }}
                          </div>
                          <dl class="grid gap-x-4 gap-y-1 text-[11px] sm:grid-cols-2 xl:grid-cols-3">
                            <template v-if="!isSingleErrorField(event)">
                            <template v-for="[key, value] in eventExtraFields(event)" :key="`${event.seq}-extra-${key}`">
                              <dt class="text-muted">{{ key }}</dt>
                              <dd class="break-words whitespace-pre-wrap" :class="genericValueClass(value)" :title="value">{{ value }}</dd>
                            </template>
                            </template>
                          </dl>
                        </div>
                      </div>
                    </li>
                  </ol>
                </div>
                <button
                  v-if="showDetailScrollTop"
                  type="button"
                  class="absolute bottom-3 right-3 inline-flex h-9 w-9 items-center justify-center rounded-full border border-border/70 bg-background/85 text-foreground shadow-lg backdrop-blur transition hover:bg-background"
                  aria-label="Scroll timeline to top"
                  @click="scrollDetailToTop"
                >
                  <ChevronUp class="h-4 w-4" />
                </button>
                </div>
              </TabsContent>
              <TabsContent value="payload" class="min-h-0 flex-1 mt-0 pt-1">
                <div class="relative h-full">
                <div ref="payloadScrollRef" class="h-full space-y-4 overflow-y-auto rounded-2xl border border-border/60 bg-muted/10 p-5" @scroll="handleDetailScroll">
                  <section class="rounded-2xl border border-border/60 bg-background/40 px-5 py-4">
                    <div class="flex flex-wrap items-start justify-between gap-4">
                      <div>
                        <p class="text-[11px] font-semibold uppercase tracking-[0.14em] text-muted">Job payload</p>
                        <div class="mt-3 flex flex-wrap items-center gap-3">
                          <span class="inspect-status border-divider bg-secondary text-foreground">
                            {{ inspectListLeadValue(selectedInspectRecord.summary) }}
                          </span>
                          <p class="text-xl font-semibold leading-tight text-foreground">
                            {{ inspectListPrimaryValue(selectedInspectRecord.summary) }}
                          </p>
                        </div>
                        <div class="mt-3 flex flex-wrap items-center gap-2 text-xs text-sky-700 dark:text-sky-300">
                          <Package class="h-3.5 w-3.5 shrink-0 opacity-80" />
                          <span>{{ jobPayloadKindLabel }}</span>
                          <span>•</span>
                          <span>{{ jobPayloadBytesLabel }}</span>
                          <span v-if="jobPayloadTruncated">• truncated</span>
                        </div>
                      </div>
                      <div class="flex items-center gap-3 text-[12px] text-muted">
                        <span>{{ formatTimeAgo(selectedInspectRecord.summary.started_at) || "just now" }}</span>
                      </div>
                    </div>
                  </section>
                  <section class="rounded-2xl border border-border/60 bg-background/40 p-4">
                    <div class="mb-4 flex items-center justify-between gap-3">
                      <div class="inline-flex items-center gap-2 text-sm font-medium text-foreground">
                        <span>Payload</span>
                        <span class="inline-flex items-center justify-center rounded-md bg-muted/60 px-1.5 py-0.5 text-[11px] text-muted">{{ jobPayloadKindLabel }}</span>
                      </div>
                      <div class="flex items-center gap-2">
                        <button
                          type="button"
                          class="inline-flex h-6 items-center gap-1 rounded-md border border-border/60 bg-background/50 px-2 text-[11px] font-medium text-foreground transition hover:bg-background/80"
                          @click="copyBody('Job payload', jobPayloadRaw)"
                        >
                          <Copy class="h-3 w-3" />
                          Copy raw
                        </button>
                        <button
                          v-if="jobPayloadIsJSON"
                          type="button"
                          class="inline-flex h-6 items-center gap-1 rounded-md border border-border/60 bg-background/50 px-2 text-[11px] font-medium text-foreground transition hover:bg-background/80"
                          @click="copyBody('Job payload', jobPayloadPretty)"
                        >
                          <Copy class="h-3 w-3" />
                          Copy pretty
                        </button>
                      </div>
                    </div>
                    <div
                      v-if="jobPayloadIsEmpty"
                      class="flex min-h-40 items-center justify-center rounded-[1.1rem] border border-border/50 bg-muted/10 px-6 py-8 text-center"
                    >
                      <div class="flex items-center gap-4 text-muted">
                        <Package class="h-12 w-12 opacity-70" />
                        <div class="text-left">
                          <p class="text-2xl font-medium text-foreground/80">No job payload</p>
                        </div>
                      </div>
                    </div>
                    <div v-else class="overflow-x-auto rounded-[1.1rem] border border-border/50 bg-muted/10 px-4 py-3">
                      <pre class="whitespace-pre text-[12px] leading-6 text-foreground/85"><code v-html="jobPayloadDisplayHTML"></code></pre>
                    </div>
                  </section>
                </div>
                <button
                  v-if="showDetailScrollTop"
                  type="button"
                  class="absolute bottom-3 right-3 inline-flex h-9 w-9 items-center justify-center rounded-full border border-border/70 bg-background/85 text-foreground shadow-lg backdrop-blur transition hover:bg-background"
                  aria-label="Scroll payload detail to top"
                  @click="scrollDetailToTop"
                >
                  <ChevronUp class="h-4 w-4" />
                </button>
                </div>
              </TabsContent>
              <TabsContent v-if="showRequestTab" value="request" class="min-h-0 flex-1 mt-0 pt-1">
                <div class="relative h-full">
                <div ref="requestScrollRef" class="h-full space-y-4 overflow-y-auto rounded-2xl border border-border/60 bg-muted/10 p-5" @scroll="handleDetailScroll">
                  <section class="rounded-2xl border border-border/60 bg-background/40 px-5 py-4">
                    <div class="flex flex-wrap items-start justify-between gap-4">
                      <div>
                        <p class="text-[11px] font-semibold uppercase tracking-[0.14em] text-muted">Request</p>
                        <div class="mt-3 flex flex-wrap items-center gap-3">
                          <span :class="['inline-flex rounded-lg border px-2.5 py-1 text-sm font-semibold leading-none', methodPillClass(requestExchange?.method)]">
                            {{ requestExchange?.method || "GET" }}
                          </span>
                          <p class="text-xl font-semibold leading-tight text-foreground">
                            {{ requestPathOnly || "/" }}
                          </p>
                        </div>
                        <div class="mt-3 flex items-center gap-2 text-xs text-sky-700 dark:text-sky-300">
                          <Link2 class="h-3.5 w-3.5 shrink-0 opacity-80" />
                          <span class="break-all">{{ requestURL }}</span>
                        </div>
                      </div>
                      <div class="flex items-center gap-3 text-[12px] text-muted">
                        <span class="text-emerald-700 dark:text-emerald-300">{{ requestDurationDisplay }}</span>
                        <span>•</span>
                        <span>{{ requestApproxBytesLabel }}</span>
                        <span>•</span>
                        <span>{{ formatTimeAgo(selectedInspectRecord.summary.started_at) || "just now" }}</span>
                      </div>
                    </div>
                  </section>
                  <section class="overflow-hidden rounded-2xl border border-border/60 bg-background/40">
                    <div class="flex items-center justify-between gap-3 border-b border-border/60 px-4 py-2.5">
                      <button
                        type="button"
                        class="inline-flex items-center gap-2 text-left text-sm font-medium text-foreground transition hover:text-foreground/80"
                        @click="requestHeadersOpen = !requestHeadersOpen"
                      >
                        <ChevronDown class="h-3.5 w-3.5 transition-transform" :class="requestHeadersOpen ? 'rotate-0' : '-rotate-90'" />
                        <span>Headers</span>
                        <span class="inline-flex min-w-6 items-center justify-center rounded-md bg-muted/60 px-1.5 py-0.5 text-[11px] text-muted">{{ requestHeaderCount }}</span>
                      </button>
                      <button
                        v-if="requestHeaderCount > 0"
                        type="button"
                        class="inline-flex h-6 items-center gap-1 rounded-md border border-border/60 bg-background/50 px-2 text-[11px] font-medium text-foreground transition hover:bg-background/80"
                        @click="copyHeadersBlock('Request headers', requestHeaderEntries)"
                      >
                        <Copy class="h-3 w-3" />
                        Copy all
                      </button>
                    </div>
                    <div v-if="requestHeadersOpen">
                      <div v-if="requestHeaderCount > 0">
                        <div class="grid grid-cols-[14rem_minmax(0,1fr)_2rem] border-b border-border/60 px-4 py-1.5 text-[11px] text-muted">
                          <span>Header</span>
                          <span class="pl-2">Value</span>
                          <span></span>
                        </div>
                        <div
                          v-for="[key, value] in requestHeaderEntries"
                          :key="`request-${key}`"
                          class="grid grid-cols-[14rem_minmax(0,1fr)_2rem] items-start gap-3 border-b border-border/60 px-4 py-1.5 last:border-b-0"
                        >
                          <div class="text-[13px] font-medium leading-5 text-foreground">{{ key }}</div>
                          <div class="min-w-0 break-words whitespace-pre-wrap font-mono text-[12px] leading-5 text-foreground/85" :title="value">{{ value }}</div>
                          <button
                            type="button"
                            class="mt-0.5 inline-flex h-6 w-6 items-center justify-center rounded-md border border-border/50 bg-background/40 text-muted transition hover:bg-background/70 hover:text-foreground"
                            :aria-label="`Copy header ${key}`"
                            @click="copyHeaderValue(key, value)"
                          >
                            <Copy class="h-3 w-3" />
                          </button>
                        </div>
                      </div>
                      <div v-else class="px-5 py-6 text-sm text-muted">No request headers</div>
                    </div>
                  </section>
                  <section class="rounded-2xl border border-border/60 bg-background/40 p-4">
                    <div class="mb-4 flex items-center justify-between gap-3">
                      <button
                        type="button"
                        class="inline-flex items-center gap-2 text-left text-sm font-medium text-foreground transition hover:text-foreground/80"
                        @click="requestBodyOpen = !requestBodyOpen"
                      >
                        <ChevronDown class="h-3.5 w-3.5 transition-transform" :class="requestBodyOpen ? 'rotate-0' : '-rotate-90'" />
                        <span>Body</span>
                        <span class="inline-flex items-center justify-center rounded-md bg-muted/60 px-1.5 py-0.5 text-[11px] text-muted">{{ requestBodyKindLabel }}</span>
                      </button>
                      <div class="flex items-center gap-2">
                        <button
                          type="button"
                          class="inline-flex h-6 items-center gap-1 rounded-md border border-border/60 bg-background/50 px-2 text-[11px] font-medium text-foreground transition hover:bg-background/80"
                          @click="copyBody('Request body', requestBodyRaw)"
                        >
                          <Copy class="h-3 w-3" />
                          Copy raw
                        </button>
                        <button
                          v-if="requestBodyIsJSON"
                          type="button"
                          class="inline-flex h-6 items-center gap-1 rounded-md border border-border/60 bg-background/50 px-2 text-[11px] font-medium text-foreground transition hover:bg-background/80"
                          @click="copyBody('Request body', requestBodyPretty)"
                        >
                          <Copy class="h-3 w-3" />
                          Copy pretty
                        </button>
                      </div>
                    </div>
                    <div v-if="requestBodyOpen">
                      <div
                        v-if="requestBodyIsEmpty"
                        class="flex min-h-40 items-center justify-center rounded-[1.1rem] border border-border/50 bg-muted/10 px-6 py-8 text-center"
                      >
                        <div class="flex items-center gap-4 text-muted">
                          <ScrollText class="h-12 w-12 opacity-70" />
                          <div class="text-left">
                            <p class="text-2xl font-medium text-foreground/80">No request body</p>
                          </div>
                        </div>
                      </div>
                      <div v-else class="overflow-x-auto rounded-[1.1rem] border border-border/50 bg-muted/10 px-4 py-3">
                        <pre class="whitespace-pre text-[12px] leading-6 text-foreground/85"><code v-html="requestBodyDisplayHTML"></code></pre>
                      </div>
                    </div>
                  </section>
                </div>
                <button
                  v-if="showDetailScrollTop"
                  type="button"
                  class="absolute bottom-3 right-3 inline-flex h-9 w-9 items-center justify-center rounded-full border border-border/70 bg-background/85 text-foreground shadow-lg backdrop-blur transition hover:bg-background"
                  aria-label="Scroll request detail to top"
                  @click="scrollDetailToTop"
                >
                  <ChevronUp class="h-4 w-4" />
                </button>
                </div>
              </TabsContent>
              <TabsContent v-if="showResponseTab" value="response" class="min-h-0 flex-1 mt-0 pt-1">
                <div class="relative h-full">
                <div ref="responseScrollRef" class="h-full space-y-4 overflow-y-auto rounded-2xl border border-border/60 bg-muted/10 p-5" @scroll="handleDetailScroll">
                  <section class="rounded-2xl border border-border/60 bg-background/40 px-5 py-4">
                    <div class="flex flex-wrap items-start justify-between gap-4">
                      <div>
                        <p class="text-[11px] font-semibold uppercase tracking-[0.14em] text-muted">Response</p>
                        <div class="mt-3 flex flex-wrap items-center gap-3">
                          <span :class="['inline-flex rounded-lg border px-2.5 py-1 text-sm font-semibold leading-none', statusPillClass(requestStatusCode)]">
                            {{ requestStatusCode || "?" }}
                          </span>
                          <p class="text-xl font-semibold leading-tight text-foreground">
                            {{ responseStatusLine }}
                          </p>
                        </div>
                        <div class="mt-3 flex items-center gap-2 text-xs text-sky-700 dark:text-sky-300">
                          <ScrollText class="h-3.5 w-3.5 shrink-0 opacity-80" />
                          <span class="break-all">{{ responseContentType }}</span>
                        </div>
                      </div>
                      <div class="flex items-center gap-3 text-[12px] text-muted">
                        <span class="text-emerald-700 dark:text-emerald-300">{{ requestDurationDisplay }}</span>
                        <span>•</span>
                        <span>{{ responseApproxBytesLabel }}</span>
                        <span>•</span>
                        <span>{{ formatTimeAgo(selectedInspectRecord.summary.started_at) || "just now" }}</span>
                      </div>
                    </div>
                  </section>
                  <section class="overflow-hidden rounded-2xl border border-border/60 bg-background/40">
                    <div class="flex items-center justify-between gap-3 border-b border-border/60 px-4 py-2.5">
                      <button
                        type="button"
                        class="inline-flex items-center gap-2 text-left text-sm font-medium text-foreground transition hover:text-foreground/80"
                        @click="responseHeadersOpen = !responseHeadersOpen"
                      >
                        <ChevronDown class="h-3.5 w-3.5 transition-transform" :class="responseHeadersOpen ? 'rotate-0' : '-rotate-90'" />
                        <span>Headers</span>
                        <span class="inline-flex min-w-6 items-center justify-center rounded-md bg-muted/60 px-1.5 py-0.5 text-[11px] text-muted">{{ responseHeaderCount }}</span>
                      </button>
                      <button
                        v-if="responseHeaderCount > 0"
                        type="button"
                        class="inline-flex h-6 items-center gap-1 rounded-md border border-border/60 bg-background/50 px-2 text-[11px] font-medium text-foreground transition hover:bg-background/80"
                        @click="copyHeadersBlock('Response headers', responseHeaderEntries)"
                      >
                        <Copy class="h-3 w-3" />
                        Copy all
                      </button>
                    </div>
                    <div v-if="responseHeadersOpen">
                      <div v-if="responseHeaderCount > 0">
                        <div class="grid grid-cols-[14rem_minmax(0,1fr)_2rem] border-b border-border/60 px-4 py-1.5 text-[11px] text-muted">
                          <span>Header</span>
                          <span class="pl-2">Value</span>
                          <span></span>
                        </div>
                        <div
                          v-for="[key, value] in responseHeaderEntries"
                          :key="`response-${key}`"
                          class="grid grid-cols-[14rem_minmax(0,1fr)_2rem] items-start gap-3 border-b border-border/60 px-4 py-1.5 last:border-b-0"
                        >
                          <div class="text-[13px] font-medium leading-5 text-foreground">{{ key }}</div>
                          <div class="min-w-0 break-words whitespace-pre-wrap font-mono text-[12px] leading-5 text-foreground/85" :title="value">{{ value }}</div>
                          <button
                            type="button"
                            class="mt-0.5 inline-flex h-6 w-6 items-center justify-center rounded-md border border-border/50 bg-background/40 text-muted transition hover:bg-background/70 hover:text-foreground"
                            :aria-label="`Copy header ${key}`"
                            @click="copyHeaderValue(key, value)"
                          >
                            <Copy class="h-3 w-3" />
                          </button>
                        </div>
                      </div>
                      <div v-else class="px-5 py-6 text-sm text-muted">No response headers</div>
                    </div>
                  </section>
                  <section class="rounded-2xl border border-border/60 bg-background/40 p-4">
                    <div class="mb-4 flex items-center justify-between gap-3">
                      <button
                        type="button"
                        class="inline-flex items-center gap-2 text-left text-sm font-medium text-foreground transition hover:text-foreground/80"
                        @click="responseBodyOpen = !responseBodyOpen"
                      >
                        <ChevronDown class="h-3.5 w-3.5 transition-transform" :class="responseBodyOpen ? 'rotate-0' : '-rotate-90'" />
                        <span>Body</span>
                        <span class="inline-flex items-center justify-center rounded-md bg-muted/60 px-1.5 py-0.5 text-[11px] text-muted">{{ responseBodyKindLabel }}</span>
                      </button>
                      <div class="flex items-center gap-2">
                        <button
                          type="button"
                          class="inline-flex h-6 items-center gap-1 rounded-md border border-border/60 bg-background/50 px-2 text-[11px] font-medium text-foreground transition hover:bg-background/80"
                          @click="copyBody('Response body', responseBodyRaw)"
                        >
                          <Copy class="h-3 w-3" />
                          Copy raw
                        </button>
                        <button
                          v-if="responseBodyIsJSON"
                          type="button"
                          class="inline-flex h-6 items-center gap-1 rounded-md border border-border/60 bg-background/50 px-2 text-[11px] font-medium text-foreground transition hover:bg-background/80"
                          @click="copyBody('Response body', responseBodyPretty)"
                        >
                          <Copy class="h-3 w-3" />
                          Copy pretty
                        </button>
                      </div>
                    </div>
                    <div v-if="responseBodyOpen">
                      <div
                        v-if="responseBodyIsEmpty"
                        class="flex min-h-40 items-center justify-center rounded-[1.1rem] border border-border/50 bg-muted/10 px-6 py-8 text-center"
                      >
                        <div class="flex items-center gap-4 text-muted">
                          <ScrollText class="h-12 w-12 opacity-70" />
                          <div class="text-left">
                            <p class="text-2xl font-medium text-foreground/80">No response body</p>
                          </div>
                        </div>
                      </div>
                      <div v-else class="overflow-x-auto rounded-[1.1rem] border border-border/50 bg-muted/10 px-4 py-3">
                        <pre class="whitespace-pre text-[12px] leading-6 text-foreground/85"><code v-html="responseBodyDisplayHTML"></code></pre>
                      </div>
                    </div>
                  </section>
                </div>
                <button
                  v-if="showDetailScrollTop"
                  type="button"
                  class="absolute bottom-3 right-3 inline-flex h-9 w-9 items-center justify-center rounded-full border border-border/70 bg-background/85 text-foreground shadow-lg backdrop-blur transition hover:bg-background"
                  aria-label="Scroll response detail to top"
                  @click="scrollDetailToTop"
                >
                  <ChevronUp class="h-4 w-4" />
                </button>
                </div>
              </TabsContent>
            </Tabs>
        </template>
        <div v-else class="inspect-empty">
          <Workflow class="size-6 text-muted" />
          <h2>{{ loadingSelectedInspect ? "Loading inspect" : inspectUnavailable ? "Inspect unavailable" : "Select an inspect" }}</h2>
          <p v-if="!loadingSelectedInspect">
            {{ inspectUnavailable ? "The record may have expired from the retained history." : "Open a record to see its timeline and captured data." }}
          </p>
        </div>
      </section>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from "vue";
import { Binary, Bot, ChevronDown, ChevronUp, ClipboardList, Copy, Database, HardDrive, Link2, Package, Radio, Route, ScrollText, Search, Tag, Terminal, TriangleAlert, Workflow } from "lucide-vue-next";
import { useRoute, useRouter } from "vue-router";
import TraceWorkflow from "../components/TraceWorkflow.vue";
import EditorDropdown from "../components/EditorDropdown.vue";
import { selectInspectID } from "../lib/inspect-links";
import { toast } from "vue-sonner";
import { lighthousePath } from "../lib/base-path";
import { formatJSONDisplay, maybePrettyJSON, renderBodyHTML } from "../lib/json-preview";
import Button from "../components/ui/button/Button.vue";
import FormField from "../components/ui/form/FormField.vue";
import Input from "../components/ui/input/Input.vue";
import RefreshButton from "../components/ui/button/RefreshButton.vue";
import { Badge } from "../components/ui/badge";
import Switch from "../components/ui/switch/Switch.vue";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "../components/ui/select";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "../components/ui/tabs";

type InspectSummary = {
  trace_id: string;
  otel_trace_id?: string;
  span_id?: string;
  parent_span_id?: string;
  source: string;
  app?: string;
  agent_key?: string;
  group_key?: string;
  instance_key?: string;
  name: string;
  status: string;
  started_at: string;
  updated_at: string;
  ended_at?: string;
  duration_ms?: number;
  event_count: number;
  labels?: Record<string, string>;
  _display_name?: string;
  _method?: string;
  _status_lower?: string;
  _started_at_ms?: number;
  _is_internal?: boolean;
  _search_text?: string;
};

type InspectEvent = {
  seq: number;
  at: string;
  kind: string;
  level?: string;
  name?: string;
  message?: string;
  status?: string;
  http?: {
    method?: string;
    scheme?: string;
    host?: string;
    uri?: string;
    request_body?: string;
    request_headers_raw?: Array<{ name?: unknown; value?: unknown }> | Record<string, unknown>;
    request_body_raw?: string;
    response_status?: number;
    response_headers?: Array<{ name?: unknown; value?: unknown }> | Record<string, unknown>;
    response_body?: string;
  };
  attributes?: Record<string, unknown>;
};

type InspectRecord = {
  summary: InspectSummary;
  events: InspectEvent[];
};

type HTTPExchange = {
  method: string;
  scheme: string;
  host: string;
  uri: string;
  requestHeaders: Record<string, string>;
  requestBody: string;
  rawRequestHeaders: Record<string, string>;
  rawRequestBody: string;
  responseStatus: number;
  responseHeaders: Record<string, string>;
  responseBody: string;
};

type InlineField = {
  key: string;
  label?: string;
  value: string;
  labelClassName?: string;
  valueClassName?: string;
};

const allSelectValue = "__all__";
const allStatusValue = "__all_status__";
const allTimeValue = "__all_time__";
const inspectListFetchLimit = 1000;
const focusRefreshCooldownMs = 2_000;
const refreshing = ref(false);
const loadingSelectedInspect = ref(false);
const inspectUnavailable = ref(false);
const inspects = ref<InspectSummary[]>([]);
const selectedInspectId = ref("");
const selectedInspectRecord = ref<InspectRecord | null>(null);
const inspectDetailCache = new Map<string, InspectRecord>();
const searchInputRef = ref<{ focus: () => void } | null>(null);
const inspectListRef = ref<HTMLElement | null>(null);
const timelineScrollRef = ref<HTMLElement | null>(null);
const payloadScrollRef = ref<HTMLElement | null>(null);
const requestScrollRef = ref<HTMLElement | null>(null);
const responseScrollRef = ref<HTMLElement | null>(null);
const inspectDetailRef = ref<HTMLElement | null>(null);
const listError = ref("");
const detailError = ref("");
let listToken = 0;
let disposed = false;
const query = ref("");
const sourceFilter = ref("");
const queueFilter = ref("");
const historyScope = computed(() => ({
  agent: String(route.query.agent || ""),
  queue: String(route.query.queue || ""),
  execution: String(route.query.execution || ""),
}));
const hasHistoryScope = computed(() => Object.values(historyScope.value).some(Boolean));
const jobFields = computed(() => ["connection", "driver", "queue", "attempt", "job_id", "dispatch_id"]
  .filter(key => selectedInspectRecord.value?.summary.labels?.[key]));
const queueIdentity = (capture:InspectSummary) => [capture.labels?.connection,capture.labels?.driver].filter(Boolean).join(" · ");
const queueOptions = computed(() => [...new Set(inspects.value.map(queueIdentity).filter(Boolean))].sort());
const statusFilter = ref("");
const timeWindow = ref("");
const showInternal = ref(false);
const liveRefreshEnabled = ref(true);
const route = useRoute();
const router = useRouter();
const activeInspectTab = ref("timeline");
const inspectTabs = new Set(["timeline", "payload", "request", "response"]);
const desiredInspectTab = ref("timeline");
const requestHeadersOpen = ref(true);
const responseHeadersOpen = ref(true);
const requestBodyOpen = ref(true);
const responseBodyOpen = ref(true);
const initialInspectScrollDone = ref(false);
const inspectRowRefs = new Map<string, HTMLElement>();
const lastRefreshAt = ref(0);
const showInspectListScrollTop = ref(false);
const showDetailScrollTop = ref(false);
const inspectListScrollTop = ref(0);
const inspectListViewportHeight = ref(0);
let selectedInspectLoadToken = 0;
const inspectListHeaderHeightPx = 32;
const inspectListRowHeightPx = 42;
const inspectListOverscan = 12;
const newInspectHighlightMs = 3_000;
const newInspectIds = ref(new Set<string>());
const newInspectTimers = new Map<string, number>();
const liveRefreshIntervalMs = 5_000;
let liveRefreshTimer: number | null = null;

const isEditableTarget = (target: EventTarget | null) => {
  if (!(target instanceof HTMLElement)) return false;
  if (target.isContentEditable) return true;
  const tag = target.tagName.toLowerCase();
  return tag === "input" || tag === "textarea" || tag === "select";
};

const handleGlobalSearchShortcut = (event: KeyboardEvent) => {
  if (event.key !== "/" || event.metaKey || event.ctrlKey || event.altKey) return;
  if (isEditableTarget(event.target)) return;
  event.preventDefault();
  searchInputRef.value?.focus();
};

const clearFormInputs = () => {
  if (hasHistoryScope.value) {
    void router.replace({ path: route.path, query: {} });
    return;
  }
  query.value = "";
  sourceFilter.value = "";
  queueFilter.value = "";
  statusFilter.value = "";
  timeWindow.value = "";
};

const clearNewInspectTimer = (inspectID: string) => {
  const timer = newInspectTimers.get(inspectID);
  if (timer !== undefined) {
    window.clearTimeout(timer);
    newInspectTimers.delete(inspectID);
  }
};

const markInspectAsNew = (inspectID: string) => {
  if (!inspectID) return;
  clearNewInspectTimer(inspectID);
  const next = new Set(newInspectIds.value);
  next.add(inspectID);
  newInspectIds.value = next;
  const timer = window.setTimeout(() => {
    const updated = new Set(newInspectIds.value);
    updated.delete(inspectID);
    newInspectIds.value = updated;
    newInspectTimers.delete(inspectID);
  }, newInspectHighlightMs);
  newInspectTimers.set(inspectID, timer);
};

const reconcileNewInspectHighlights = (nextInspects: InspectSummary[]) => {
  const previousIds = new Set(inspects.value.map((inspect) => inspect.trace_id));
  const nextIds = new Set(nextInspects.map((inspect) => inspect.trace_id));
  for (const inspectID of Array.from(newInspectIds.value)) {
    if (!nextIds.has(inspectID)) {
      clearNewInspectTimer(inspectID);
      const updated = new Set(newInspectIds.value);
      updated.delete(inspectID);
      newInspectIds.value = updated;
    }
  }
  if (previousIds.size === 0 || lastRefreshAt.value === 0) return;
  for (const inspect of nextInspects) {
    if (!previousIds.has(inspect.trace_id)) {
      markInspectAsNew(inspect.trace_id);
    }
  }
};

const asObject = (value: unknown): Record<string, unknown> => {
  if (!value || typeof value !== "object" || Array.isArray(value)) return {};
  return value as Record<string, unknown>;
};

const readObjectField = (record: Record<string, unknown>, lower: string, upper = "") => {
  if (record[lower] !== undefined) return record[lower];
  if (upper && record[upper] !== undefined) return record[upper];
  return undefined;
};

const normalizeInspectEvent = (value: unknown): InspectEvent => {
  const raw = asObject(value);
  return {
    seq: Number(readObjectField(raw, "seq", "Seq") || 0),
    at: String(readObjectField(raw, "at", "At") || ""),
    kind: String(readObjectField(raw, "kind", "Kind") || ""),
    level: String(readObjectField(raw, "level", "Level") || ""),
    name: String(readObjectField(raw, "name", "Name") || ""),
    message: String(readObjectField(raw, "message", "Message") || ""),
    status: String(readObjectField(raw, "status", "Status") || ""),
    http: asObject(readObjectField(raw, "http", "HTTP")) as InspectEvent["http"],
    attributes: asObject(readObjectField(raw, "attributes", "Attributes")),
  };
};

const normalizeInspectRecord = (value: unknown): InspectRecord => {
  const raw = asObject(value);
  const summary = asObject(readObjectField(raw, "summary", "Summary"));
  const eventsRaw = readObjectField(raw, "events", "Events");
  const events = Array.isArray(eventsRaw) ? eventsRaw.map(normalizeInspectEvent) : [];
  return {
    summary: {
      trace_id: String(readObjectField(summary, "trace_id", "TraceID") || ""),
      otel_trace_id: String(readObjectField(summary, "otel_trace_id", "OTelTraceID") || ""),
      span_id: String(readObjectField(summary, "span_id", "SpanID") || ""),
      parent_span_id: String(readObjectField(summary, "parent_span_id", "ParentSpanID") || ""),
      agent_key: String(readObjectField(summary, "agent_key", "AgentKey") || ""),
      source: String(readObjectField(summary, "source", "Source") || ""),
      name: String(readObjectField(summary, "name", "Name") || ""),
      status: String(readObjectField(summary, "status", "Status") || ""),
      started_at: String(readObjectField(summary, "started_at", "StartedAt") || ""),
      updated_at: String(readObjectField(summary, "updated_at", "UpdatedAt") || ""),
      ended_at: String(readObjectField(summary, "ended_at", "EndedAt") || ""),
      duration_ms: Number(readObjectField(summary, "duration_ms", "DurationMS") || 0),
      event_count: Number(readObjectField(summary, "event_count", "EventCount") || events.length),
      labels: asObject(readObjectField(summary, "labels", "Labels")) as Record<string, string>,
    },
    events,
  };
};

const inspectTitle = computed(() => String(route.meta.inspectTitle || route.meta.title || "Inspect"));
const inspectSource = computed(() => String(route.meta.inspectSource || "").trim());
const showSourceFilter = computed(() => inspectSource.value === "");
const searchPlaceholder = computed(() => {
  switch (inspectSource.value) {
    case "http":
      return "Request path or id";
    case "cli":
      return "Command name or id";
    case "jobs":
      return "Job name or id";
    case "events":
      return "Event topic or id";
    case "scheduler":
      return "Schedule name or id";
    default:
      return "Inspect record or id";
  }
});
const inspectRecordLabel = computed(() => {
  switch (inspectSource.value) {
    case "http":
      return "request";
    case "cli":
      return "command";
    case "jobs":
      return "job";
    case "events":
      return "event";
    case "scheduler":
      return "schedule";
    default:
      return "record";
  }
});

const activeInspectListSource = computed(() => String(inspectSource.value || sourceFilter.value || "").trim().toLowerCase());

const inspectListLeadHeader = computed(() => {
  switch (activeInspectListSource.value) {
    case "http":
      return "Method";
    case "cli":
      return "Type";
    case "jobs":
      return "Kind";
    case "events":
      return "Kind";
    case "scheduler":
      return "Kind";
    default:
      return "Type";
  }
});

const inspectListPrimaryHeader = computed(() => {
  switch (activeInspectListSource.value) {
    case "http":
      return "Path";
    case "cli":
      return "Command";
    case "jobs":
      return "Job";
    case "events":
      return "Topic";
    case "scheduler":
      return "Schedule";
    default:
      return "Name";
  }
});

const inspectListGridColumnsClass = computed(() => {
  switch (activeInspectListSource.value) {
    case "cli":
    case "jobs":
    case "events":
    case "scheduler":
      return "grid-cols-[3.7rem_minmax(0,1fr)_3.6rem_2.75rem_3.9rem]";
    case "http":
    default:
      return "grid-cols-[2.85rem_minmax(0,1fr)_3.6rem_2.75rem_3.5rem]";
  }
});

const sourceFilterModel = computed({
  get: () => (showSourceFilter.value ? sourceFilter.value || allSelectValue : inspectSource.value || allSelectValue),
  set: (value: string) => {
    if (!showSourceFilter.value) return;
    sourceFilter.value = value === allSelectValue ? "" : value;
  },
});

const sourceOptions = computed(() =>
  Array.from(new Set(inspects.value.map((inspect) => inspect.source).filter(Boolean))).sort()
);

const showSourceBadgeInList = computed(() => !inspectSource.value);

const statusOptions = computed(() =>
  Array.from(new Set(inspects.value.map((inspect) => String(inspect.status || "").trim().toLowerCase()).filter(Boolean))).sort()
);

const statusFilterModel = computed({
  get: () => statusFilter.value || allStatusValue,
  set: (value: string) => {
    statusFilter.value = value === allStatusValue ? "" : value;
  },
});

const timeWindowModel = computed({
  get: () => timeWindow.value || allTimeValue,
  set: (value: string) => {
    timeWindow.value = value === allTimeValue ? "" : value;
  },
});

const hasActiveFormInputs = computed(() =>
  Boolean(hasHistoryScope.value || query.value.trim() || queueFilter.value || sourceFilter.value || statusFilter.value || timeWindow.value)
);

const inspectCountLabel = computed(() => {
  const count = filteredInspects.value.length;
  return count + " " + inspectRecordLabel.value + (count === 1 ? "" : "s");
});

const filteredInspectIndexMap = computed(() => {
  const map = new Map<string, number>();
  filteredInspects.value.forEach((inspect, index) => map.set(inspect.trace_id, index));
  return map;
});

const filteredInspects = computed(() => {
  const needle = query.value.trim().toLowerCase();
  const now = Date.now();
  const minStartedAt = resolveTimeWindowStart(now, timeWindow.value);
  return inspects.value.filter((inspect) => {
    if (!showInternal.value && inspect._is_internal) return false;
    if (inspectSource.value && inspect.source !== inspectSource.value) return false;
    if (!inspectSource.value && sourceFilter.value && inspect.source !== sourceFilter.value) return false;
    const scope = historyScope.value;
    if (scope.agent && inspect.agent_key !== scope.agent) return false;
    if (scope.queue && inspect.labels?.queue !== scope.queue) return false;
    if (scope.execution && (inspect.labels?.job_name || inspect.name) !== scope.execution) return false;
    if (queueFilter.value && queueIdentity(inspect) !== queueFilter.value) return false;
    if (statusFilter.value && inspect._status_lower !== statusFilter.value) return false;
    if (minStartedAt > 0) {
      const startedAt = inspect._started_at_ms || 0;
      if (!Number.isFinite(startedAt) || startedAt < minStartedAt) return false;
    }
    if (!needle) return true;
    return String(inspect._search_text || "").includes(needle);
  });
});

const visibleInspectRange = computed(() => {
  const listLength = filteredInspects.value.length;
  const viewport = Math.max(inspectListViewportHeight.value, 1);
  const scrollTop = Math.max(0, inspectListScrollTop.value - inspectListHeaderHeightPx);
  const start = Math.max(0, Math.floor(scrollTop / inspectListRowHeightPx) - inspectListOverscan);
  const visibleCount = Math.ceil(viewport / inspectListRowHeightPx) + (inspectListOverscan * 2);
  const end = Math.min(listLength, start + visibleCount);
  return { start, end };
});

const visibleFilteredInspects = computed(() =>
  filteredInspects.value.slice(visibleInspectRange.value.start, visibleInspectRange.value.end)
);

const inspectListTopSpacerHeight = computed(() => visibleInspectRange.value.start * inspectListRowHeightPx);
const inspectListBottomSpacerHeight = computed(() =>
  Math.max(0, (filteredInspects.value.length - visibleInspectRange.value.end) * inspectListRowHeightPx)
);

const showScrollToSelectedPill = computed(() => {
  const selectedIndex = filteredInspectIndexMap.value.get(selectedInspectId.value);
  if (selectedIndex === undefined) return false;
  const rowTop = inspectListHeaderHeightPx + (selectedIndex * inspectListRowHeightPx);
  const rowBottom = rowTop + inspectListRowHeightPx;
  const visibleTop = inspectListScrollTop.value;
  const visibleBottom = visibleTop + inspectListViewportHeight.value;
  return rowTop < visibleTop || rowBottom > visibleBottom;
});

const setInspectRowRef = (inspectID: string, el: unknown) => {
  if (el instanceof HTMLElement) {
    inspectRowRefs.set(inspectID, el);
    return;
  }
  inspectRowRefs.delete(inspectID);
};

const sleep = (ms: number) => new Promise((resolve) => window.setTimeout(resolve, ms));

const focusInspectRow = async (inspectID: string) => {
  if (!inspectID) return;
  await nextTick();
  await nextTick();
  inspectRowRefs.get(inspectID)?.focus();
};

const scrollSelectedInspectIntoView = async (behavior: ScrollBehavior = "smooth") => {
  if (!selectedInspectId.value) return false;
  const container = inspectListRef.value;
  const index = filteredInspectIndexMap.value.get(selectedInspectId.value);
  if (!container || index === undefined) return false;
  const rowTop = inspectListHeaderHeightPx + (index * inspectListRowHeightPx);
  const rowBottom = rowTop + inspectListRowHeightPx;
  const visibleTop = container.scrollTop;
  const visibleBottom = visibleTop + container.clientHeight;
  if (rowTop >= visibleTop && rowBottom <= visibleBottom) return true;
  const nextTop = rowTop < visibleTop ? rowTop : Math.max(0, rowBottom - container.clientHeight);
  container.scrollTo({ top: nextTop, behavior });
  return true;
};

const scrollSelectedInspectIntoViewWithRetry = async (behavior: ScrollBehavior = "smooth") => {
  const delays = [0, 50, 120, 250];
  for (const delay of delays) {
    if (delay > 0) {
      await sleep(delay);
    }
    if (await scrollSelectedInspectIntoView(behavior)) {
      return true;
    }
  }
  return false;
};

const selectInspectByIndex = async (index: number) => {
  if (filteredInspects.value.length === 0) return;
  const clampedIndex = Math.max(0, Math.min(index, filteredInspects.value.length - 1));
  const inspectID = filteredInspects.value[clampedIndex]?.trace_id || "";
  if (!inspectID) return;
  await selectInspect(inspectID);
  await focusInspectRow(inspectID);
  await scrollSelectedInspectIntoView("auto");
};

const handleInspectListKeydown = async (event: KeyboardEvent) => {
  const target = event.target as HTMLElement | null;
  const tagName = String(target?.tagName || "").toLowerCase();
  if (target?.isContentEditable || tagName === "input" || tagName === "textarea" || tagName === "select") {
    return;
  }

  const currentIndex = filteredInspects.value.findIndex((inspect) => inspect.trace_id === selectedInspectId.value);
  switch (event.key) {
    case "ArrowDown":
      event.preventDefault();
      await selectInspectByIndex(currentIndex >= 0 ? currentIndex + 1 : 0);
      return;
    case "ArrowUp":
      event.preventDefault();
      await selectInspectByIndex(currentIndex >= 0 ? currentIndex - 1 : filteredInspects.value.length - 1);
      return;
    case "Home":
      event.preventDefault();
      await selectInspectByIndex(0);
      return;
    case "End":
      event.preventDefault();
      await selectInspectByIndex(filteredInspects.value.length - 1);
      return;
  }
};

const normalizeHeaderMap = (value: unknown): Record<string, string> => {
  if (Array.isArray(value)) {
    const out: Record<string, string> = {};
    for (const entry of value) {
      if (!entry || typeof entry !== "object") continue;
      const name = String((entry as Record<string, unknown>).name || "").trim();
      if (!name) continue;
      const raw = (entry as Record<string, unknown>).value;
      if (raw === undefined || raw === null) continue;
      out[name] = typeof raw === "string" ? raw : JSON.stringify(raw);
    }
    return out;
  }
  if (!value || typeof value !== "object" || Array.isArray(value)) return {};
  const out: Record<string, string> = {};
  for (const [key, raw] of Object.entries(value as Record<string, unknown>)) {
    const name = String(key || "").trim();
    if (!name) continue;
    if (raw === undefined || raw === null) continue;
    out[name] = typeof raw === "string" ? raw : JSON.stringify(raw);
  }
  return out;
};

const redactInspectHeaderValue = (name: string, value: string): string => {
  const normalized = String(name || "").trim().toLowerCase();
  if (!normalized) return value;
  switch (normalized) {
    case "authorization":
    case "proxy-authorization":
    case "cookie":
    case "set-cookie":
    case "x-api-key":
    case "x-auth-token":
    case "x-csrf-token":
    case "x-forwarded-access-token":
      return "[redacted]";
    default:
      return value;
  }
};

const redactedHeaderMap = (headers: Record<string, string>): Record<string, string> => {
  const out: Record<string, string> = {};
  for (const [key, value] of Object.entries(headers)) {
    out[key] = redactInspectHeaderValue(key, value);
  }
  return out;
};

const selectedInspectEventView = computed(() => {
  if (!selectedInspectRecord.value) {
    return {
      requestExchangeEvent: null as InspectEvent | null,
      requestLogEvent: null as InspectEvent | null,
      timelineEvents: [] as InspectEvent[],
    };
  }
  const sortedEvents = selectedInspectRecord.value.events
    .slice()
    .sort((left, right) => {
      const leftSeq = Number(left.seq || 0);
      const rightSeq = Number(right.seq || 0);
      if (leftSeq !== rightSeq) return leftSeq - rightSeq;
      const leftAt = new Date(left.at || 0).getTime();
      const rightAt = new Date(right.at || 0).getTime();
      if (leftAt !== rightAt) return leftAt - rightAt;
      return String(left.name || left.message || "").localeCompare(String(right.name || right.message || ""));
    });
  let requestExchangeEvent: InspectEvent | null = null;
  let requestLogEvent: InspectEvent | null = null;
  const timelineEvents: InspectEvent[] = [];
  for (const event of sortedEvents) {
    if (!requestExchangeEvent && event.kind === "http" && event.name === "http_exchange") {
      requestExchangeEvent = event;
    }
    if (!requestLogEvent && event.kind === "log" && event.message === "HTTP Request") {
      requestLogEvent = event;
    }
    timelineEvents.push(event);
  }
  return { requestExchangeEvent, requestLogEvent, timelineEvents };
});

const requestExchange = computed<HTTPExchange | null>(() => {
  const event = selectedInspectEventView.value.requestExchangeEvent;
  if (!event) return null;
  const http = event.http;
  const rawRequestHeaders = normalizeHeaderMap(http?.request_headers_raw ?? event.attributes?.request_headers_raw);
  const requestHeaders = normalizeHeaderMap(event.attributes?.request_headers);
  const responseHeaders = normalizeHeaderMap(http?.response_headers ?? event.attributes?.response_headers);
  return {
    method: String(http?.method || readAttr(event, "method")),
    scheme: String(http?.scheme || readAttr(event, "scheme")),
    host: String(http?.host || readAttr(event, "host")),
    uri: String(http?.uri || readAttr(event, "uri")),
    requestHeaders: Object.keys(requestHeaders).length > 0 ? requestHeaders : redactedHeaderMap(rawRequestHeaders),
    requestBody: String(http?.request_body || readAttr(event, "request_body")),
    rawRequestHeaders,
    rawRequestBody: String(http?.request_body_raw || readAttr(event, "request_body_raw")),
    responseStatus: Number(http?.response_status ?? event.attributes?.response_status) || 0,
    responseHeaders,
    responseBody: String(http?.response_body || readAttr(event, "response_body")),
  };
});

const requestLogEvent = computed<InspectEvent | null>(() => selectedInspectEventView.value.requestLogEvent);

const selectedInspectSource = computed(() => String(selectedInspectRecord.value?.summary.source || "").trim().toLowerCase());

const jobPayloadEvent = computed<InspectEvent | null>(() => {
  if (selectedInspectSource.value !== "jobs" || !selectedInspectRecord.value) {
    return null;
  }
  return selectedInspectRecord.value.events.find((event) => event.kind === "annotation" && event.name === "job_payload") || null;
});

const showPayloadTab = computed(() => !!jobPayloadEvent.value);
const showRequestTab = computed(() => !!requestExchange.value);
const showResponseTab = computed(() => !!requestExchange.value);

const normalizeInspectTab = (value: unknown) => {
  const tab = typeof value === "string" ? value.trim().toLowerCase() : "";
  return inspectTabs.has(tab) ? tab : "timeline";
};

const inspectTabAvailable = (tab: string) => {
  switch (normalizeInspectTab(tab)) {
    case "payload":
      return showPayloadTab.value;
    case "request":
      return showRequestTab.value;
    case "response":
      return showResponseTab.value;
    case "timeline":
    default:
      return true;
  }
};

const applyDesiredInspectTab = () => {
  const normalized = normalizeInspectTab(desiredInspectTab.value);
  if (!inspectTabAvailable(normalized) && normalized !== "timeline") {
    activeInspectTab.value = "timeline";
    syncInspectTabToRoute("timeline");
    return;
  }
  activeInspectTab.value = normalized;
};

const eventKind = ref("");
const eventKinds = computed(() => [...new Set(selectedInspectEventView.value.timelineEvents.map(e => e.kind))].sort());
const timelineEvents = computed(() => selectedInspectEventView.value.timelineEvents.filter(event => {
  if (!eventKind.value) return true;
  if (eventKind.value === "slow") return event.kind === "query" && eventDurationParts(event).durationMs >= 100;
  return event.kind === eventKind.value;
}));
const stackText = (event: InspectEvent) => readAttr(event, "exception.stacktrace") || readAttr(event, "stacktrace") || readAttr(event, "stack");
const frame = (line: string) => {
  const match = line.trim().match(/^((?:[\w.-]+\/)*[\w.-]+\.go):(\d+)(?:\s|$)/);
  if (!match || match[1].split("/").includes("..")) return;
  return { path: match[1], line: Number(match[2]) };
};

const inspectURL = (exchange: HTTPExchange) => {
  const uri = String(exchange.uri || "").trim();
  if (uri.startsWith("http://") || uri.startsWith("https://")) return uri;
  const scheme = String(exchange.scheme || "http").trim() || "http";
  const host = String(exchange.host || "").trim();
  if (!host) return uri || "/";
  const path = uri.startsWith("/") ? uri : `/${uri}`;
  return `${scheme}://${host}${path}`;
};

const requestLine = computed(() => {
  if (!requestExchange.value) return "";
  const method = requestExchange.value.method || "GET";
  const uri = requestExchange.value.uri || "/";
  return `${method} ${uri}`;
});

const requestURL = computed(() => (requestExchange.value ? inspectURL(requestExchange.value) : ""));

const requestHostname = computed(() => {
  if (!requestExchange.value) return "";
  const rawHost = String(requestExchange.value.host || "").trim();
  if (!rawHost) return "";
  return rawHost.replace(/:\d+$/, "");
});

const requestPathOnly = computed(() => {
  if (!requestExchange.value) return "";
  try {
    const url = new URL(inspectURL(requestExchange.value));
    return url.pathname || "/";
  } catch {
    const uri = String(requestExchange.value.uri || "").trim();
    if (!uri) return "/";
    const q = uri.indexOf("?");
    return q >= 0 ? uri.slice(0, q) : uri;
  }
});

const requestStatusCode = computed(() => {
  if (requestExchange.value?.responseStatus) return requestExchange.value.responseStatus;
  return Number(requestLogEvent.value?.attributes?.status) || 0;
});

const requestRemoteIP = computed(() => readAttr(requestLogEvent.value, "remote_ip"));

const sortedEntries = (record: Record<string, string>) =>
  Object.entries(record).sort(([left], [right]) => left.localeCompare(right));

const requestHeaderEntries = computed(() =>
  activeInspectTab.value === "request" && requestExchange.value ? sortedEntries(requestExchange.value.requestHeaders) : []
);
const responseHeaderEntries = computed(() =>
  activeInspectTab.value === "response" && requestExchange.value ? sortedEntries(requestExchange.value.responseHeaders) : []
);
const requestHeaderCount = computed(() => requestHeaderEntries.value.length);
const responseHeaderCount = computed(() => responseHeaderEntries.value.length);

const requestBodyRaw = computed(() => {
  if (!requestExchange.value) return "";
  return requestExchange.value.requestBody || "(empty)";
});

const responseBodyRaw = computed(() => {
  if (!requestExchange.value) return "";
  return requestExchange.value.responseBody || "(empty)";
});

const requestBodyPretty = computed(() => (activeInspectTab.value === "request" ? formatJSONDisplay(requestBodyRaw.value) : ""));
const responseBodyPretty = computed(() => (activeInspectTab.value === "response" ? formatJSONDisplay(responseBodyRaw.value) : ""));
const requestBodyIsJSON = computed(() => activeInspectTab.value === "request" && maybePrettyJSON(requestBodyRaw.value) !== null);
const responseBodyIsJSON = computed(() => activeInspectTab.value === "response" && maybePrettyJSON(responseBodyRaw.value) !== null);
const requestBodyIsEmpty = computed(() => requestBodyRaw.value === "(empty)");
const responseBodyIsEmpty = computed(() => responseBodyRaw.value === "(empty)");
const requestBodyKindLabel = computed(() => {
  if (requestBodyIsEmpty.value) return "empty";
  return requestBodyIsJSON.value ? "json" : "text";
});
const responseBodyKindLabel = computed(() => {
  if (responseBodyIsEmpty.value) return "empty";
  return responseBodyIsJSON.value ? "json" : "text";
});

const requestBodyDisplayHTML = computed(() => (activeInspectTab.value === "request" ? renderBodyHTML(requestBodyRaw.value) : ""));
const responseBodyDisplayHTML = computed(() => (activeInspectTab.value === "response" ? renderBodyHTML(responseBodyRaw.value) : ""));

const requestDurationDisplay = computed(() => {
  const durationNs = Number(readAttr(requestLogEvent.value, "latency_ns")) || 0;
  const durationMs = Number(readAttr(requestLogEvent.value, "latency_ms")) || (durationNs > 0 ? durationNs / 1_000_000 : 0);
  return formatDuration(durationMs, durationNs);
});

const requestApproxBytes = computed(() => {
  if (!requestExchange.value) return 0;
  const lines = [`${requestExchange.value.method || "GET"} ${requestExchange.value.uri || "/"}`];
  for (const [key, value] of requestHeaderEntries.value) {
    lines.push(`${key}: ${value}`);
  }
  if (!requestBodyIsEmpty.value) {
    lines.push(requestBodyRaw.value);
  }
  return new TextEncoder().encode(lines.join("\n")).length;
});

const requestApproxBytesLabel = computed(() => {
  const bytes = requestApproxBytes.value;
  if (bytes < 1024) return `${bytes} B`;
  return `${(bytes / 1024).toFixed(1).replace(/\.0$/, "")} KB`;
});

const responseContentType = computed(() => {
  const entry = responseHeaderEntries.value.find(([key]) => key.toLowerCase() === "content-type");
  return entry?.[1] || "unknown content type";
});

const responseApproxBytes = computed(() => {
  if (!requestExchange.value) return 0;
  const lines = [`Status ${requestExchange.value.responseStatus || 0}`];
  for (const [key, value] of responseHeaderEntries.value) {
    lines.push(`${key}: ${value}`);
  }
  if (!responseBodyIsEmpty.value) {
    lines.push(responseBodyRaw.value);
  }
  return new TextEncoder().encode(lines.join("\n")).length;
});

const responseApproxBytesLabel = computed(() => {
  const bytes = responseApproxBytes.value;
  if (bytes < 1024) return `${bytes} B`;
  return `${(bytes / 1024).toFixed(1).replace(/\.0$/, "")} KB`;
});

const responseStatusLine = computed(() => {
  if (!requestExchange.value) return "";
  const code = requestExchange.value.responseStatus;
  return code > 0 ? `Status ${code}` : "Status unknown";
});

const jobPayloadRaw = computed(() => readAttr(jobPayloadEvent.value, "payload"));
const jobPayloadPretty = computed(() => (activeInspectTab.value === "payload" ? formatJSONDisplay(jobPayloadRaw.value) : ""));
const jobPayloadIsJSON = computed(() => activeInspectTab.value === "payload" && maybePrettyJSON(jobPayloadRaw.value) !== null);
const jobPayloadIsEmpty = computed(() => String(jobPayloadRaw.value || "").trim() === "");
const jobPayloadKindLabel = computed(() => {
  const explicit = readAttr(jobPayloadEvent.value, "payload_kind");
  if (explicit) return explicit;
  if (jobPayloadIsEmpty.value) return "empty";
  return jobPayloadIsJSON.value ? "json" : "text";
});
const jobPayloadDisplayHTML = computed(() => (activeInspectTab.value === "payload" ? renderBodyHTML(jobPayloadRaw.value) : ""));
const jobPayloadBytes = computed(() => Number(readAttr(jobPayloadEvent.value, "payload_bytes")) || new TextEncoder().encode(jobPayloadRaw.value).length);
const jobPayloadBytesLabel = computed(() => {
  const bytes = jobPayloadBytes.value;
  if (bytes < 1024) return `${bytes} B`;
  return `${(bytes / 1024).toFixed(1).replace(/\.0$/, "")} KB`;
});
const jobPayloadTruncated = computed(() => readAttr(jobPayloadEvent.value, "payload_truncated") === "true");

const shellEscape = (value: string) => `'${String(value).replaceAll("'", `'\"'\"'`)}'`;

const copyCurl = async () => {
  if (!requestExchange.value) return;
  try {
    const exchange = requestExchange.value;
    const url = inspectURL(exchange);
    const requestHeaders = Object.keys(exchange.rawRequestHeaders).length > 0 ? exchange.rawRequestHeaders : exchange.requestHeaders;
    const requestBody = exchange.rawRequestBody || exchange.requestBody;
    const lines: string[] = ["curl"];
    if (exchange.method && exchange.method.toUpperCase() !== "GET") {
      lines.push(`\t-X ${shellEscape(exchange.method.toUpperCase())}`);
    }
    for (const [key, value] of sortedEntries(requestHeaders)) {
      const lowerKey = key.toLowerCase();
      if (lowerKey === "host" || lowerKey === "content-length") continue;
      lines.push(`\t-H ${shellEscape(`${key}: ${value}`)}`);
    }
    if (requestBody) {
      lines.push(`\t--data-raw ${shellEscape(requestBody)}`);
    }
    lines.push(`\t${shellEscape(url)}`);
    const command = lines.join(" \\\n");
    await navigator.clipboard.writeText(command);
    toast.success("Request copied as curl command");
  } catch (err: any) {
    toast.error(err?.message || "Unable to copy curl command.");
  }
};

const copyHeaderValue = async (key: string, value: string) => {
  try {
    await navigator.clipboard.writeText(value);
    toast.success(`${key} copied`);
  } catch (err: any) {
    toast.error(err?.message || "Unable to copy header value.");
  }
};

const copyHeadersBlock = async (label: string, entries: Array<[string, string]>) => {
  try {
    const text = entries.map(([key, value]) => `${key}: ${value}`).join("\n");
    await navigator.clipboard.writeText(text);
    toast.success(`${label} copied`);
  } catch (err: any) {
    toast.error(err?.message || `Unable to copy ${label.toLowerCase()}.`);
  }
};

const copyBody = async (label: string, value: string) => {
  try {
    await navigator.clipboard.writeText(value);
    toast.success(`${label} copied`);
  } catch (err: any) {
    toast.error(err?.message || `Unable to copy ${label.toLowerCase()}.`);
  }
};

const copyQueryShape = async (event: InspectEvent) => {
  const shape = eventShapePreview(event);
  if (!shape) return;
  try {
    await navigator.clipboard.writeText(shape);
    toast.success("Normalized query copied");
  } catch (err: any) {
    toast.error(err?.message || "Unable to copy normalized query.");
  }
};

const copyRawQuery = async (event: InspectEvent) => {
  const raw = readAttr(event, "raw_sql");
  if (!raw) return;
  try {
    await navigator.clipboard.writeText(raw);
    toast.success("Raw query copied");
  } catch (err: any) {
    toast.error(err?.message || "Unable to copy raw query.");
  }
};

const copyInspectID = async (inspectID: string, label = "Inspect ID") => {
  try {
    await navigator.clipboard.writeText(inspectID);
    toast.success(`${label} copied`);
  } catch (err: any) {
    toast.error(err?.message || `Unable to copy ${label.toLowerCase()}.`);
  }
};

const refresh = async () => {
  const token = ++listToken;
  refreshing.value = true;
  try {
    const requestedSource = inspectSource.value || sourceFilter.value;
    const sourceQuery = requestedSource ? `&source=${encodeURIComponent(requestedSource)}` : "";
    const res = await fetch(lighthousePath(`/api/inspect?limit=${inspectListFetchLimit}${sourceQuery}`), {signal: AbortSignal.timeout(8000)});
    if (!res.ok) throw new Error();
    const payload = (await res.json()) as { inspects?: InspectSummary[] };
    if (disposed || token !== listToken) return;
    listError.value = "";
    const nextInspects = (payload.inspects || []).map(enrichInspectSummary);
    reconcileNewInspectHighlights(nextInspects);
    inspects.value = nextInspects;
    selectedInspectId.value = selectInspectID(
      readRouteInspectID(),
      selectedInspectId.value,
      filteredInspects.value.map((inspect) => inspect.trace_id),
    );
    await loadSelectedInspect();
    lastRefreshAt.value = Date.now();
  } catch {
    if (token === listToken) listError.value = "Could not refresh captured activity.";
  } finally {
    if (token === listToken) refreshing.value = false;
  }
};

const maybeRefreshOnWindowFocus = async () => {
  if (document.visibilityState !== "visible") return;
  if (refreshing.value) return;
  if (Date.now() - lastRefreshAt.value < focusRefreshCooldownMs) return;
  await refresh();
};

const handleVisibilityChange = () => {
  syncLiveRefresh();
  if (document.visibilityState !== "visible") return;
  if (refreshing.value) return;
  void refresh();
};

const handleWindowFocus = () => {
  void maybeRefreshOnWindowFocus();
};

const handleWindowResize = () => {
  inspectListViewportHeight.value = inspectListRef.value?.clientHeight || 0;
  updateDetailScrollTopVisibility();
};

const loadSelectedInspect = async () => {
  const loadToken = ++selectedInspectLoadToken;
  detailError.value = "";
  inspectUnavailable.value = false;
  if (!selectedInspectId.value) {
    selectedInspectRecord.value = null;
    loadingSelectedInspect.value = false;
    activeInspectTab.value = "timeline";
    return;
  }
  const requestedInspectID = selectedInspectId.value;
  const cached = inspectDetailCache.get(requestedInspectID);
  if (cached) {
    selectedInspectRecord.value = cached;
    loadingSelectedInspect.value = false;
    applyDesiredInspectTab();
    return;
  }
  loadingSelectedInspect.value = true;
  selectedInspectRecord.value = null;
  try {
    const res = await fetch(lighthousePath(`/api/inspect/${encodeURIComponent(requestedInspectID)}`), {signal: AbortSignal.timeout(8000)});
    if (!res.ok && res.status !== 404) throw new Error();
    if (loadToken !== selectedInspectLoadToken) return;
    if (!res.ok) {
      inspectDetailCache.delete(requestedInspectID);
      inspects.value = inspects.value.filter((inspect) => inspect.trace_id !== requestedInspectID);
      const nextInspectID = selectInspectID(readRouteInspectID(), "", filteredInspects.value.map((inspect) => inspect.trace_id));
      if (nextInspectID && nextInspectID !== requestedInspectID) {
        selectedInspectId.value = nextInspectID;
        syncInspectToRoute(nextInspectID);
        void loadSelectedInspect();
        return;
      }
      selectedInspectRecord.value = null;
      inspectUnavailable.value = true;
      loadingSelectedInspect.value = false;
      activeInspectTab.value = "timeline";
      return;
    }
    const record = normalizeInspectRecord(await res.json());
    if (loadToken !== selectedInspectLoadToken || disposed) return;
    if (inspectDetailCache.size >= 50) inspectDetailCache.delete(inspectDetailCache.keys().next().value);
    inspectDetailCache.set(requestedInspectID, record);
    selectedInspectRecord.value = record;
    loadingSelectedInspect.value = false;
    applyDesiredInspectTab();
  } catch {
    if (loadToken !== selectedInspectLoadToken) return;
    loadingSelectedInspect.value = false;
    detailError.value = "Could not load this capture.";
  }
};

const scrollTopThresholdPx = 160;

const activeDetailScrollContainer = computed(() => {
  switch (activeInspectTab.value) {
    case "payload":
      return payloadScrollRef.value;
    case "request":
      return requestScrollRef.value;
    case "response":
      return responseScrollRef.value;
    default:
      return timelineScrollRef.value;
  }
});

const updateInspectListScrollTopVisibility = () => {
  showInspectListScrollTop.value = (inspectListRef.value?.scrollTop || 0) > scrollTopThresholdPx;
};

const updateDetailScrollTopVisibility = () => {
  showDetailScrollTop.value = (activeDetailScrollContainer.value?.scrollTop || 0) > scrollTopThresholdPx;
};

const handleInspectListScroll = () => {
  inspectListScrollTop.value = inspectListRef.value?.scrollTop || 0;
  inspectListViewportHeight.value = inspectListRef.value?.clientHeight || 0;
  updateInspectListScrollTopVisibility();
};

const handleDetailScroll = () => {
  updateDetailScrollTopVisibility();
};

const scrollInspectListToTop = () => {
  inspectListRef.value?.scrollTo({ top: 0, behavior: "smooth" });
};

const scrollInspectListToSelected = () => {
  void scrollSelectedInspectIntoView("smooth");
};

const scrollDetailToTop = () => {
  activeDetailScrollContainer.value?.scrollTo({ top: 0, behavior: "smooth" });
};

const stopLiveRefresh = () => {
  if (liveRefreshTimer !== null) {
    window.clearInterval(liveRefreshTimer);
    liveRefreshTimer = null;
  }
};

const syncLiveRefresh = () => {
  stopLiveRefresh();
  if (!liveRefreshEnabled.value) return;
  if (document.visibilityState !== "visible") return;
  liveRefreshTimer = window.setInterval(() => {
    if (refreshing.value) return;
    void refresh();
  }, liveRefreshIntervalMs);
};

const openInspect = async (inspectID: string) => {
  await selectInspect(inspectID);
  if (inspectDetailRef.value && getComputedStyle(inspectDetailRef.value).getPropertyValue("--inspect-stacked").trim() === "1") {
    inspectDetailRef.value.focus();
  }
};

const selectInspect = async (inspectID: string) => {
  if (selectedInspectId.value === inspectID && selectedInspectRecord.value?.summary.trace_id === inspectID) return;
  selectedInspectId.value = inspectID;
  syncInspectToRoute(inspectID);
  void loadSelectedInspect();
};

const readRouteInspectID = () => {
  const inspect = route.query.inspect;
  return typeof inspect === "string" ? inspect.trim() : "";
};

const syncInspectToRoute = (inspectID: string) => {
  const current = readRouteInspectID();
  const currentTab = normalizeInspectTab(route.query.tab);
  if (current === inspectID && currentTab === activeInspectTab.value) return;
  router.replace({
    query: {
      ...route.query,
      inspect: inspectID || undefined,
      tab: activeInspectTab.value === "timeline" ? undefined : activeInspectTab.value,
    },
  });
};

const syncInspectTabToRoute = (tab: string) => {
  const normalized = normalizeInspectTab(tab);
  const currentTab = normalizeInspectTab(route.query.tab);
  if (currentTab === normalized) return;
  router.replace({
    query: {
      ...route.query,
      tab: normalized === "timeline" ? undefined : normalized,
    },
  });
};

const parseHTTPInspectName = (inspect: InspectSummary) => {
  if (String(inspect.source || "").trim().toLowerCase() !== "http") {
    return { method: "", path: "" };
  }
  const name = String(inspect.name || "").trim();
  const spaceIndex = name.indexOf(" ");
  if (spaceIndex <= 0) {
    return { method: "", path: name };
  }
  const method = name.slice(0, spaceIndex).trim();
  const path = name.slice(spaceIndex + 1).trim();
  return { method, path };
};

const isInternalInspect = (inspect: InspectSummary) => {
  const path = String(parseHTTPInspectName(inspect).path || inspect.labels?.path || "").trim().toLowerCase();
  const name = String(inspect.name || "").trim().toLowerCase();
  return path.startsWith("/lighthouse/") || name.includes("/lighthouse/");
};

const resolveTimeWindowStart = (now: number, windowValue: string) => {
  switch (String(windowValue || "").trim()) {
    case "5m":
      return now - (5 * 60 * 1000);
    case "15m":
      return now - (15 * 60 * 1000);
    case "1h":
      return now - (60 * 60 * 1000);
    case "6h":
      return now - (6 * 60 * 60 * 1000);
    case "24h":
      return now - (24 * 60 * 60 * 1000);
    default:
      return 0;
  }
};

const inspectSearchFields = (inspect: InspectSummary) => {
  const fields = new Set<string>();
  const add = (value: unknown) => {
    const text = String(value || "").trim().toLowerCase();
    if (text) fields.add(text);
  };
  add(inspect.trace_id);
  add(inspect.otel_trace_id);
  add(inspect.span_id);
  add(inspect.source);
  add(inspect.app);
  add(inspect.agent_key);
  add(inspect.group_key);
  add(inspect.instance_key);
  add(inspect.name);
  add(inspect.status);
  add(inspectDisplayName(inspect));
  for (const [key, value] of Object.entries(inspect.labels || {})) {
    add(key);
    add(value);
    add(`${key}:${value}`);
  }
  const source = String(inspect.source || "").trim().toLowerCase();
  switch (source) {
    case "http":
      add(parseHTTPInspectName(inspect).path);
      add(parseHTTPInspectName(inspect).method);
      break;
    case "jobs":
    case "scheduler":
      add(inspect.labels?.job_name);
      break;
    case "events":
      add(inspect.labels?.topic);
      add(inspect.labels?.bus);
      add(inspect.labels?.handler);
      break;
    case "cli":
      add(inspect.labels?.command);
      add(inspect.labels?.command_name);
      break;
  }
  return Array.from(fields);
};

const enrichInspectSummary = (inspect: InspectSummary): InspectSummary => {
  const parsed = parseHTTPInspectName(inspect);
  const displayName = parsed.path && parsed.path !== inspect.name ? parsed.path : (inspect.name || "Inspect");
  const method = String(parsed.method || "").trim();
  const statusLower = String(inspect.status || "").trim().toLowerCase();
  const startedAtMs = new Date(inspect.started_at).getTime();
  const internal = isInternalInspect(inspect);
  const searchText = inspectSearchFields({ ...inspect, _display_name: displayName, _method: method })
    .join("\n");
  return {
    ...inspect,
    _display_name: displayName,
    _method: method,
    _status_lower: statusLower,
    _started_at_ms: Number.isFinite(startedAtMs) ? startedAtMs : 0,
    _is_internal: internal,
    _search_text: searchText,
  };
};

const inspectDisplayName = (inspect: InspectSummary) => {
  return inspect._display_name || inspect.name || "Inspect";
};

const inspectMethod = (inspect: InspectSummary) => {
  return inspect._method || "";
};

const inspectListLeadValue = (inspect: InspectSummary) => {
  const source = String(inspect.source || "").trim().toLowerCase();
  switch (source) {
    case "http":
      return inspectMethod(inspect) || "HTTP";
    case "cli":
      return "CLI";
    case "jobs":
      return String(inspect.labels?.kind || "job").trim().toUpperCase();
    case "events":
      return "EVENT";
    case "scheduler":
      return String(inspect.labels?.target_kind || "schedule").trim().toUpperCase();
    default:
      return String(inspect.source || "app").trim().toUpperCase();
  }
};

const inspectListPrimaryValue = (inspect: InspectSummary) => {
  const source = String(inspect.source || "").trim().toLowerCase();
  switch (source) {
    case "http":
      return inspectDisplayName(inspect) || inspect.name || inspect.trace_id;
    case "cli":
      return String(inspect.labels?.command_name || inspect.labels?.command || inspect.name || inspect.trace_id).trim();
    case "jobs":
      return String(inspect.labels?.job_name || inspect.name || inspect.trace_id).trim();
    case "events":
      return String(inspect.labels?.topic || inspect.name || inspect.trace_id).trim();
    case "scheduler":
      return String(inspect.labels?.job_name || inspect.name || inspect.trace_id).trim();
    default:
      return inspectDisplayName(inspect) || inspect.name || inspect.trace_id;
  }
};

const shortInspectID = (inspectID: string) => {
  const value = String(inspectID || "").trim();
  if (value.length <= 14) return value;
  return value.slice(0, 14);
};

const inspectStatusCode = (inspect: InspectSummary) => {
  const value = String(inspect.labels?.status_code || "").trim();
  return /^\d+$/.test(value) ? value : "";
};

const statusCodeClass = (statusCode: string) => {
  const code = Number(statusCode);
  if (!Number.isFinite(code)) return "text-muted";
  if (code >= 500) return "text-rose-600 dark:text-rose-400";
  if (code >= 400) return "text-amber-600 dark:text-amber-400";
  if (code >= 200) return "text-emerald-600 dark:text-emerald-400";
  return "text-muted";
};

const statusDotClass = (statusCode: string) => {
  const code = Number(statusCode);
  if (!Number.isFinite(code)) return "bg-border";
  if (code >= 500) return "bg-rose-400";
  if (code >= 400) return "bg-amber-400";
  if (code >= 200) return "bg-emerald-400";
  return "bg-border";
};

const inspectSourceIcon = (source?: string) => {
  switch ((source || "").trim()) {
    case "http":
      return Route;
    case "cli":
      return Terminal;
    case "jobs":
      return Bot;
    case "events":
      return Radio;
    case "scheduler":
      return ClipboardList;
    case "startup":
      return Tag;
    default:
      return Binary;
  }
};

const primaryLabelEntry = (inspect: InspectSummary) => {
  const entries = labelEntries(inspect.labels);
  if (entries.length === 0) return null;
  return entries[0];
};

const primaryLabelKey = (inspect: InspectSummary) => primaryLabelEntry(inspect)?.[0] || "";
const primaryLabelValue = (inspect: InspectSummary) => primaryLabelEntry(inspect)?.[1] || "";
const secondaryLabelEntries = (inspect: InspectSummary) => labelEntries(inspect.labels).slice(1);

const formatDateTime = (value?: string) => {
  if (!value) return "--";
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return value;
  return date.toLocaleString([], {
    year: "numeric",
    month: "2-digit",
    day: "2-digit",
    hour: "2-digit",
    minute: "2-digit",
    second: "2-digit",
    hour12: false,
  });
};

const formatTime = (value?: string) => {
  if (!value) return "--";
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return value;
  return date.toLocaleTimeString([], {
    hour: "2-digit",
    minute: "2-digit",
    second: "2-digit",
    hour12: false,
  });
};

const formatTimeAgo = (value?: string) => {
  if (!value) return "";
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return "";
  const deltaMs = Math.max(0, Date.now() - date.getTime());
  if (deltaMs < 1000) return "just now";
  const deltaSeconds = Math.round(deltaMs / 1000);
  if (deltaSeconds < 60) return `${deltaSeconds}s ago`;
  const deltaMinutes = Math.round(deltaSeconds / 60);
  if (deltaMinutes < 60) return `${deltaMinutes}m ago`;
  const deltaHours = Math.round(deltaMinutes / 60);
  if (deltaHours < 24) return `${deltaHours}h ago`;
  const deltaDays = Math.round(deltaHours / 24);
  return `${deltaDays}d ago`;
};

const formatRounded = (value: number, digits: number) => {
  const rounded = value.toFixed(digits);
  return rounded.replace(/\.0+$|(\.\d*[1-9])0+$/, "$1");
};

const formatDuration = (durationMs?: number, durationNs?: number) => {
  const ns = Number(durationNs) || 0;
  if (ns > 0 && ns < 1_000_000) {
    if (ns < 1_000) return `${Math.max(1, Math.round(ns))} ns`;
    const micros = ns / 1_000;
    return `${formatRounded(micros, micros < 10 ? 1 : 0)} µs`;
  }
  const ms = Number(durationMs) || (ns > 0 ? ns / 1_000_000 : 0);
  if (ms <= 0) return "0 ms";
  if (ms < 10) {
    return `${formatRounded(ms, 2)} ms`;
  }
  if (ms < 1000) {
    return `${formatRounded(ms, ms < 100 ? 1 : 0)} ms`;
  }
  const seconds = ms / 1000;
  return `${formatRounded(seconds, seconds < 10 ? 2 : 1)} s`;
};

const durationClass = (durationMs?: number) => {
  const ms = Number(durationMs) || 0;
  if (ms < 10) return "text-emerald-700 dark:text-emerald-400";
  if (ms < 50) return "text-sky-700 dark:text-sky-400";
  if (ms < 150) return "text-amber-700 dark:text-amber-400";
  if (ms < 500) return "text-orange-700 dark:text-orange-400";
  return "text-rose-700 dark:text-rose-400";
};

const ipPillClass = "border-indigo-500/35 bg-indigo-500/10 text-indigo-700 dark:text-indigo-200";

const methodPillClass = (method?: string) => {
  switch (String(method || "").trim().toUpperCase()) {
    case "GET":
    case "HEAD":
    case "OPTIONS":
      return "border-sky-500/40 bg-sky-500/8 text-sky-700 dark:text-sky-100";
    case "POST":
      return "border-orange-500/40 bg-orange-500/10 text-orange-700 dark:text-orange-100";
    case "PUT":
    case "PATCH":
      return "border-sky-500/40 bg-sky-500/8 text-sky-700 dark:text-sky-100";
    case "DELETE":
      return "border-red-500/40 bg-red-500/10 text-red-700 dark:text-red-100";
    default:
      return "border-border/60 bg-background/40 text-foreground";
  }
};

const methodTextClass = (method?: string) => {
  switch (String(method || "").trim().toUpperCase()) {
    case "GET":
    case "HEAD":
    case "OPTIONS":
      return "text-emerald-600 dark:text-emerald-400";
    case "POST":
      return "text-violet-700 dark:text-violet-300";
    case "PUT":
    case "PATCH":
      return "text-amber-700 dark:text-amber-300";
    case "DELETE":
      return "text-rose-700 dark:text-rose-300";
    default:
      return "text-foreground";
  }
};

const statusPillClass = (statusCode?: number) => {
  const code = Number(statusCode) || 0;
  if (code >= 500) return "border-rose-500/35 bg-rose-500/10 text-rose-700 dark:text-rose-200";
  if (code >= 400) return "border-amber-500/35 bg-amber-500/10 text-amber-700 dark:text-amber-200";
  if (code >= 200 && code < 300) return "border-emerald-500/35 bg-emerald-500/10 text-emerald-700 dark:text-emerald-200";
  return "border-border/60 bg-background/40 text-foreground";
};

const executionStatusClass = (status: string) => {
  switch (status.toLowerCase()) {
    case "ok": return "border-chart-3/30 bg-chart-3/10 text-chart-3";
    case "warning": return "border-chart-4/30 bg-chart-4/10 text-chart-4";
    case "error": return "border-destructive/30 bg-destructive/10 text-destructive";
    default: return "border-border bg-secondary text-muted";
  }
};

const formatInspectOffset = (startedAt?: string, eventAt?: string) => {
  if (!startedAt || !eventAt) return "+0 ms";
  const start = new Date(startedAt).getTime();
  const at = new Date(eventAt).getTime();
  if (Number.isNaN(start) || Number.isNaN(at)) return "+0 ms";
  return `+${formatDuration(Math.max(0, at - start))}`;
};

const labelEntries = (labels?: Record<string, string>) =>
  Object.entries(labels || {}).filter(([, value]) => String(value || "").trim() !== "");

const readAttr = (event: InspectEvent | null | undefined, key: string) => {
  const value = event?.attributes?.[key];
  if (value === undefined || value === null) return "";
  if (typeof value === "boolean") return value ? "true" : "false";
  if (typeof value === "number") return Number.isFinite(value) ? `${value}` : "";
  if (typeof value === "string") return value.trim();
  return JSON.stringify(value);
};

const isJobPayloadAnnotation = (event: InspectEvent) => event.kind === "annotation" && String(event.name || "").trim() === "job_payload";
const isQueuedJobPayloadAnnotation = (event: InspectEvent) => event.kind === "annotation" && String(event.name || "").trim() === "queued_job_payload";
const isPayloadAnnotation = (event: InspectEvent) => isJobPayloadAnnotation(event) || isQueuedJobPayloadAnnotation(event);

const formatBytesLabel = (value: string) => {
  const bytes = Number(value);
  if (!Number.isFinite(bytes) || bytes <= 0) return "";
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1).replace(/\.0$/, "")} KB`;
  return `${(bytes / (1024 * 1024)).toFixed(1).replace(/\.0$/, "")} MB`;
};

const eventHeadline = (event: InspectEvent) => {
  switch (event.kind) {
    case "cache": {
      const operation = readAttr(event, "operation") || event.name || "operation";
      const cacheName = readAttr(event, "cache") || "cache";
      return `${operation} ${cacheName}`;
    }
    case "storage": {
      const operation = readAttr(event, "operation") || event.name || "operation";
      const disk = readAttr(event, "disk") || "disk";
      return `${operation} ${disk}`;
    }
    case "event": {
      const operation = readAttr(event, "operation") || event.name || "event";
      const topic = readAttr(event, "topic");
      return topic ? `${operation} ${topic}` : operation;
    }
    case "mail": {
      const name = readAttr(event, "name") || event.name || "mail";
      return `send ${name}`;
    }
    case "queue": {
      const kind = readAttr(event, "kind") || event.name || "event";
      const jobName = readAttr(event, "job_name") || "job";
      return `${kind} ${jobName}`;
    }
    case "query": {
      const operation = readAttr(event, "operation") || event.name || "query";
      const target = readAttr(event, "target");
      return target ? `${operation} ${target}` : operation;
    }
    case "http":
      return "HTTP exchange";
    case "log":
      if (isHTTPRequestLog(event)) {
        return "HTTP Request";
      }
      return event.message || "log entry";
    case "error":
      return event.message || "error";
    default:
      if (isJobPayloadAnnotation(event)) {
        return "job payload captured";
      }
      if (isQueuedJobPayloadAnnotation(event)) {
        const jobName = readAttr(event, "job_name") || "job";
        return `queued ${jobName} payload`;
      }
      return event.message || event.name || event.kind;
  }
};

const eventSubline = (event: InspectEvent) => {
  switch (event.kind) {
    case "log":
      return readAttr(event, "source");
    default:
      return "";
  }
};

const eventDurationClass = (durationMs: number) => {
  return durationClass(durationMs);
};

const eventDurationParts = (event: InspectEvent) => {
  const durationNs = Number(readAttr(event, "duration_ns")) || 0;
  const durationMs = Number(readAttr(event, "duration_ms")) || (durationNs > 0 ? durationNs / 1_000_000 : 0);
  return { durationMs, durationNs };
};

const boolValueClass = (value: string) => {
  const trimmedValue = String(value || "").trim().toLowerCase();
  if (trimmedValue === "true") return "text-emerald-700 dark:text-emerald-300";
  if (trimmedValue === "false") return "text-amber-700 dark:text-amber-300";
  return "";
};

const durationValueClass = (value: string) => {
  const text = String(value || "");
  if (text.includes("ns")) return "text-fuchsia-700 dark:text-fuchsia-300";
  if (text.includes("µs")) return "text-violet-700 dark:text-violet-300";
  const raw = Number.parseFloat(text.replace(/[^\d.-]/g, ""));
  return eventDurationClass(Number.isFinite(raw) ? raw : 0);
};

const statusValueClass = (value: string) => {
  const code = Number(String(value || "").trim());
  if (!Number.isFinite(code)) return "";
  if (code >= 500) return "text-rose-700 dark:text-rose-300";
  if (code >= 400) return "text-amber-700 dark:text-amber-300";
  if (code >= 200) return "text-emerald-700 dark:text-emerald-300";
  return "";
};

const genericValueClass = (value: string) => {
  const boolClass = boolValueClass(value);
  if (boolClass) return boolClass;
  return "text-foreground/85";
};

const isHTTPRequestLog = (event: InspectEvent) => event.kind === "log" && String(event.message || "").trim() === "HTTP Request";
const isStructuredAppLog = (event: InspectEvent) => event.kind === "log" && !isHTTPRequestLog(event);

const formatLogFieldLabel = (key: string) => key.replaceAll("_", " ");

const structuredLogFields = (event: InspectEvent): Array<[string, string]> => {
  if (!isStructuredAppLog(event)) {
    return [];
  }
  const preferredOrder = [
    "monitors_total",
    "monitors_up",
    "monitors_down",
    "monitors_pending",
    "monitors_paused",
    "incidents_open",
    "checks_last_hour",
    "maintenance_active",
  ];
  const rank = new Map(preferredOrder.map((key, index) => [key, index]));
  return Object.entries(event.attributes || {})
    .filter(([key, value]) => !["duration_ms", "duration_ns", "source"].includes(key) && value !== undefined && value !== null && `${value}` !== "")
    .map(([key, value]) => [key, typeof value === "string" ? value : JSON.stringify(value)] as [string, string])
    .sort(([a], [b]) => {
      const aRank = rank.get(a);
      const bRank = rank.get(b);
      if (aRank !== undefined || bRank !== undefined) {
        return (aRank ?? Number.MAX_SAFE_INTEGER) - (bRank ?? Number.MAX_SAFE_INTEGER);
      }
      return a.localeCompare(b);
    });
};

const eventInlineFields = (event: InspectEvent): InlineField[] => {
  const { durationMs, durationNs } = eventDurationParts(event);
  const durationField = (key = "duration"): InlineField => ({
    key,
    label: "duration",
    value: formatDuration(durationMs, durationNs),
    valueClassName: durationValueClass(formatDuration(durationMs, durationNs)),
  });
  switch (event.kind) {
    case "cache":
      return [
        pair("driver", readAttr(event, "driver")),
        pair("key", readAttr(event, "key")),
        pair("hit", readAttr(event, "hit"), boolValueClass(readAttr(event, "hit"))),
        durationField(),
      ].filter(Boolean) as InlineField[];
    case "storage":
      return [
        pair("driver", readAttr(event, "driver")),
        pair("disk", readAttr(event, "disk")),
        pair("path", readAttr(event, "path")),
        durationField(),
      ].filter(Boolean) as InlineField[];
    case "event":
      return [
        pair("bus", readAttr(event, "bus")),
        pair("driver", readAttr(event, "driver")),
        pair("handler", readAttr(event, "handler")),
        durationField(),
      ].filter(Boolean) as InlineField[];
    case "mail":
      return [
        pair("driver", readAttr(event, "driver")),
        durationField(),
      ].filter(Boolean) as InlineField[];
    case "queue":
      return [
        pair("queue", readAttr(event, "queue")),
        pair("job_key", readAttr(event, "job_key")),
        pair("attempt", readAttr(event, "attempt")),
        pair("scheduled", readAttr(event, "scheduled"), boolValueClass(readAttr(event, "scheduled"))),
        durationField(),
      ].filter(Boolean) as InlineField[];
    case "query":
      return [
        pair("connection", readAttr(event, "connection")),
        pair("driver", readAttr(event, "driver")),
        pair("fingerprint", readAttr(event, "fingerprint")),
        pair("rows", readAttr(event, "rows")),
        durationField(),
      ].filter(Boolean) as InlineField[];
    case "http": {
      const status = String(event.http?.response_status || readAttr(event, "response_status") || readAttr(event, "status"));
      return [
        pair("method", String(event.http?.method || readAttr(event, "method"))),
        pair("status", status, statusValueClass(status)),
        pair("host", String(event.http?.host || readAttr(event, "host"))),
        pair("path", String(event.http?.uri || readAttr(event, "uri"))),
      ].filter(Boolean) as InlineField[];
    }
    case "log":
      if (isHTTPRequestLog(event)) {
        return [
          pair("method", readAttr(event, "method")),
          pair("status", readAttr(event, "status"), statusValueClass(readAttr(event, "status"))),
          pair("ip", readAttr(event, "remote_ip")),
          durationField(),
        ].filter(Boolean) as InlineField[];
      }
      return [
        durationField(),
      ].filter(Boolean) as InlineField[];
    case "annotation":
      return [];
    default:
      return [];
  }
};

const eventInlineDurationField = (event: InspectEvent) => eventInlineFields(event).find((field) => field.key === "duration");

const eventInlineDuration = (event: InspectEvent) => eventInlineDurationField(event)?.value || "";

const eventInlineDurationClass = (event: InspectEvent) => eventInlineDurationField(event)?.valueClassName || "text-muted";

const eventInlineSummary = (event: InspectEvent) =>
  eventInlineFields(event)
    .filter((field) => field.key !== "duration")
    .map((field) => (field.label ? `${field.label} ${field.value}` : field.value))
    .join(" • ");

const eventKindIcon = (kind?: string) => {
  switch ((kind || "").toLowerCase()) {
    case "query":
      return Database;
    case "cache":
      return HardDrive;
    case "storage":
      return HardDrive;
    case "event":
      return Workflow;
    case "mail":
      return ScrollText;
    case "queue":
      return Package;
    case "http":
      return Route;
    case "log":
      return ScrollText;
    case "error":
      return TriangleAlert;
    case "annotation":
      return Tag;
    default:
      return Binary;
  }
};

const eventKindPillClass = (kind?: string) => {
  switch ((kind || "").toLowerCase()) {
    case "query":
      return "border-sky-500/30 bg-sky-500/10 text-sky-700 dark:text-sky-200";
    case "cache":
      return "border-amber-500/30 bg-amber-500/10 text-amber-700 dark:text-amber-200";
    case "storage":
      return "border-violet-500/30 bg-violet-500/10 text-violet-700 dark:text-violet-200";
    case "event":
      return "border-cyan-500/30 bg-cyan-500/10 text-cyan-700 dark:text-cyan-200";
    case "mail":
      return "border-emerald-500/30 bg-emerald-500/10 text-emerald-700 dark:text-emerald-200";
    case "queue":
      return "border-emerald-500/30 bg-emerald-500/10 text-emerald-700 dark:text-emerald-200";
    case "http":
      return "border-sky-500/30 bg-sky-500/10 text-sky-700 dark:text-sky-200";
    case "log":
      return "border-border/60 bg-muted/40 text-foreground";
    case "error":
      return "border-rose-500/30 bg-rose-500/10 text-rose-700 dark:text-rose-200";
    case "annotation":
      return "border-fuchsia-500/30 bg-fuchsia-500/10 text-fuchsia-700 dark:text-fuchsia-200";
    default:
      return "border-border/60 bg-muted/20 text-muted";
  }
};

const eventSummaryLine = (event: InspectEvent) => {
  switch (event.kind) {
    case "queue": {
      const queueName = readAttr(event, "queue");
      const attempt = readAttr(event, "attempt");
      const scheduled = readAttr(event, "scheduled");
      const parts = [readAttr(event, "driver"), readAttr(event, "job_key"), queueName && `queue ${queueName}`, attempt && `attempt ${attempt}`, scheduled && `scheduled ${scheduled}`].filter(Boolean);
      return parts.join(" · ");
    }
    case "event": {
      const topic = readAttr(event, "topic");
      const err = readAttr(event, "error");
      return [topic, err].filter(Boolean).join(" · ");
    }
    case "log": {
      if (isHTTPRequestLog(event)) {
        const uri = readAttr(event, "uri");
        const error = readAttr(event, "error");
        return [uri, error].filter(Boolean).join(" · ");
      }
      const attrs = structuredLogFields(event)
        .slice(0, 8)
        .map(([key, value]) => `${formatLogFieldLabel(key)} ${value}`);
      return attrs.join(" · ");
    }
    case "annotation": {
      if (!isPayloadAnnotation(event)) {
        return "";
      }
      const payloadKind = readAttr(event, "payload_kind") || "payload";
      const payloadBytes = formatBytesLabel(readAttr(event, "payload_bytes"));
      const truncated = readAttr(event, "payload_truncated") === "true" ? "truncated" : "";
      if (isQueuedJobPayloadAnnotation(event)) {
        const queueName = readAttr(event, "queue");
        return [queueName && `queue ${queueName}`, payloadKind, payloadBytes, truncated].filter(Boolean).join(" · ");
      }
      return [payloadKind, payloadBytes, truncated, "see Payload tab"].filter(Boolean).join(" · ");
    }
    default:
      return "";
  }
};

const eventShapePreview = (event: InspectEvent) => {
  if (isPayloadAnnotation(event)) return "";
  if (event.kind !== "query") return "";
  const shape = readAttr(event, "shape");
  if (shape.trim().toLowerCase() === "other") {
    return "";
  }
  return shape;
};

const escapeHTML = (value: string) =>
  value
    .replaceAll("&", "&amp;")
    .replaceAll("<", "&lt;")
    .replaceAll(">", "&gt;");

const sqlKeywords = new Set([
  "select",
  "from",
  "where",
  "order",
  "by",
  "group",
  "having",
  "limit",
  "offset",
  "insert",
  "into",
  "values",
  "update",
  "set",
  "delete",
  "join",
  "left",
  "right",
  "inner",
  "outer",
  "on",
  "and",
  "or",
  "not",
  "in",
  "is",
  "null",
  "like",
  "ilike",
  "as",
  "distinct",
  "with",
  "union",
  "all",
  "case",
  "when",
  "then",
  "else",
  "end",
  "true",
  "false",
]);

const wrapSQLToken = (className: string, value: string) => `<span class="${className}">${escapeHTML(value)}</span>`;

const highlightSQL = (sql: string) => {
  let out = "";
  let i = 0;
  while (i < sql.length) {
    const ch = sql[i];
    if (ch === "`") {
      let j = i + 1;
      while (j < sql.length && sql[j] !== "`") j += 1;
      if (j < sql.length) j += 1;
      out += wrapSQLToken("text-violet-700 dark:text-violet-300", sql.slice(i, j));
      i = j;
      continue;
    }
    if (ch === "'") {
      let j = i + 1;
      while (j < sql.length) {
        if (sql[j] === "'" && sql[j - 1] !== "\\") {
          j += 1;
          break;
        }
        j += 1;
      }
      out += wrapSQLToken("text-emerald-700 dark:text-emerald-300", sql.slice(i, j));
      i = j;
      continue;
    }
    if (ch === "?") {
      out += wrapSQLToken("text-rose-700 dark:text-rose-300", ch);
      i += 1;
      continue;
    }
    if (/\d/.test(ch)) {
      let j = i + 1;
      while (j < sql.length && /[\d.]/.test(sql[j])) j += 1;
      out += wrapSQLToken("text-amber-700 dark:text-amber-300", sql.slice(i, j));
      i = j;
      continue;
    }
    if (/[A-Za-z_]/.test(ch)) {
      let j = i + 1;
      while (j < sql.length && /[A-Za-z_]/.test(sql[j])) j += 1;
      const word = sql.slice(i, j);
      if (sqlKeywords.has(word.toLowerCase())) {
        out += wrapSQLToken("font-semibold text-sky-700 dark:text-sky-300", word);
      } else {
        out += escapeHTML(word);
      }
      i = j;
      continue;
    }
    out += escapeHTML(ch);
    i += 1;
  }
  return out;
};

const eventShapePreviewHTML = (event: InspectEvent) => highlightSQL(eventShapePreview(event));

const eventPayloadRaw = (event: InspectEvent) => (isQueuedJobPayloadAnnotation(event) ? readAttr(event, "payload") : "");
const eventPayloadPretty = (event: InspectEvent) => formatJSONDisplay(eventPayloadRaw(event));
const eventPayloadIsJSON = (event: InspectEvent) => maybePrettyJSON(eventPayloadRaw(event)) !== null;
const eventPayloadDisplayHTML = (event: InspectEvent) => renderBodyHTML(eventPayloadRaw(event));
const eventPayloadTruncated = (event: InspectEvent) => readAttr(event, "payload_truncated") === "true";
const eventPayloadBytesLabel = (event: InspectEvent) => formatBytesLabel(readAttr(event, "payload_bytes"));
const eventPayloadKindLabel = (event: InspectEvent) => {
  const explicit = readAttr(event, "payload_kind");
  if (explicit) return explicit;
  if (!eventPayloadRaw(event)) return "empty";
  return eventPayloadIsJSON(event) ? "json" : "text";
};
const eventPayloadTitle = (event: InspectEvent) => {
  if (isQueuedJobPayloadAnnotation(event)) {
    const jobName = readAttr(event, "job_name") || "job";
    return `${jobName} payload`;
  }
  return "Job payload";
};

const eventExtraFields = (event: InspectEvent): Array<[string, string]> => {
  if (isPayloadAnnotation(event)) {
    return [];
  }
  const omit = new Set(["stack", "stacktrace", "exception.stacktrace", "cache", "operation", "driver", "key", "hit", "duration_ms", "duration_ns", "queue", "job_name", "job_key", "kind", "attempt", "scheduled", "connection", "target", "fingerprint", "shape", "raw_sql", "rows", "source", "disk", "path", "bus", "topic", "handler", "name"]);
  if (isHTTPRequestLog(event)) {
    ["uri", "status", "method", "remote_ip", "latency_ms", "latency_ns", "memory_bytes"].forEach((key) => omit.add(key));
  }
  const fields: Array<[string,string]> = Object.entries(event.attributes || {})
    .filter(([key, value]) => !omit.has(key) && value !== undefined && value !== null && `${value}` !== "")
    .map(([key, value]) => [key, typeof value === "string" ? value : JSON.stringify(value)]);
  if (isStructuredAppLog(event)) {
    const promotedKeys = new Set(structuredLogFields(event).slice(0, 8).map(([key]) => key));
    return fields.filter(([key]) => !promotedKeys.has(key));
  }
  return fields;
};

const isSingleErrorField = (event: InspectEvent) => {
  const fields = eventExtraFields(event);
  return fields.length === 1 && fields[0]?.[0] === "error";
};

const singleErrorFieldValue = (event: InspectEvent) => {
  if (!isSingleErrorField(event)) {
    return "";
  }
  return eventExtraFields(event)[0]?.[1] || "";
};

const showEventExtraFields = (event: InspectEvent) => {
  if (isHTTPRequestLog(event)) {
    return eventExtraFields(event).some(([key]) => key === "error");
  }
  return eventExtraFields(event).length > 0;
};

const pair = (key: string, value: string, className?: string): InlineField | null => {
  const trimmed = String(value || "").trim();
  if (!trimmed) return null;
  return {
    key,
    label: key,
    value: trimmed,
    valueClassName: className || genericValueClass(trimmed),
  };
};

const statusBadgeVariant = (status?: string) => {
  switch ((status || "").toLowerCase()) {
    case "ok":
      return "secondary";
    case "error":
      return "destructive";
    case "warning":
      return "outline";
    default:
      return "outline";
  }
};

watch(requestExchange, (value) => {
  if (!value && activeInspectTab.value !== "timeline") {
    activeInspectTab.value = "timeline";
    syncInspectTabToRoute("timeline");
  }
});

watch(activeInspectTab, (value) => {
  const normalized = normalizeInspectTab(value);
  if (normalized !== value) {
    activeInspectTab.value = normalized;
    return;
  }
  if (!inspectTabAvailable(normalized) && normalized !== "timeline") {
    activeInspectTab.value = "timeline";
    return;
  }
  desiredInspectTab.value = normalized;
  syncInspectTabToRoute(normalized);
});

watch(() => [route.path, route.query.q, route.query.status, route.query.window, route.query.connection], () => {
  queueFilter.value = String(route.query.connection || "");
  query.value = String(route.query.q || "");
  statusFilter.value = String(route.query.status || "");
  timeWindow.value = String(route.query.window || "");
}, {immediate:true});
watch([selectedInspectId, () => route.query.kind], () => {
  eventKind.value = String(route.query.kind || "");
}, { immediate:true });
watch(eventKind, kind => {
  if (kind !== String(route.query.kind || "")) void router.replace({query:{...route.query,kind:kind || undefined}});
});
watch([sourceFilter, showInternal, inspectSource], async () => {
  await refresh();
});

watch(liveRefreshEnabled, () => {
  syncLiveRefresh();
});

watch([query, statusFilter, timeWindow, queueFilter], async () => {
  const filters = {q:query.value, status:statusFilter.value, window:timeWindow.value, connection:queueFilter.value};
  if (Object.entries(filters).every(([key,value]) => value === String(route.query[key] || ""))) return;
  const next = selectInspectID("", selectedInspectId.value, filteredInspects.value.map(item => item.trace_id));
  await router.replace({query:{ ...route.query, q:query.value || undefined, status:statusFilter.value || undefined,
    window:timeWindow.value || undefined, connection:queueFilter.value || undefined, inspect:next || undefined }});
});

watch(
  () => [route.path, route.query.inspect, route.query.tab, route.query.agent, route.query.queue, route.query.execution],
  async () => {
    desiredInspectTab.value = normalizeInspectTab(route.query.tab);
    const routeInspectID = readRouteInspectID();
    if (routeInspectID && routeInspectID !== selectedInspectId.value) {
      selectedInspectId.value = routeInspectID;
      await loadSelectedInspect();
      return;
    }
    if (!routeInspectID) {
      await refresh();
      return;
    }
    applyDesiredInspectTab();
  }
);

onMounted(async () => {
  selectedInspectId.value = readRouteInspectID();
  desiredInspectTab.value = normalizeInspectTab(route.query.tab);
  await refresh();
  if (disposed) return;
  initialInspectScrollDone.value = await scrollSelectedInspectIntoViewWithRetry("auto");
  if (disposed) return;
  document.addEventListener("visibilitychange", handleVisibilityChange);
  document.addEventListener("keydown", handleGlobalSearchShortcut);
  window.addEventListener("focus", handleWindowFocus);
  window.addEventListener("resize", handleWindowResize);
  syncLiveRefresh();
  await nextTick();
  inspectListScrollTop.value = inspectListRef.value?.scrollTop || 0;
  inspectListViewportHeight.value = inspectListRef.value?.clientHeight || 0;
  updateInspectListScrollTopVisibility();
  updateDetailScrollTopVisibility();
});

onBeforeUnmount(() => {
  disposed = true;
  selectedInspectLoadToken++;
  document.removeEventListener("visibilitychange", handleVisibilityChange);
  document.removeEventListener("keydown", handleGlobalSearchShortcut);
  window.removeEventListener("focus", handleWindowFocus);
  window.removeEventListener("resize", handleWindowResize);
  stopLiveRefresh();
  for (const timer of newInspectTimers.values()) {
    window.clearTimeout(timer);
  }
  newInspectTimers.clear();
});

watch(
  () => [filteredInspects.value.length, selectedInspectId.value],
  async () => {
    if (initialInspectScrollDone.value) return;
    initialInspectScrollDone.value = await scrollSelectedInspectIntoViewWithRetry("auto");
  }
);

watch(activeDetailScrollContainer, async () => {
  await nextTick();
  updateDetailScrollTopVisibility();
});

watch(activeInspectTab, async () => {
  await nextTick();
  updateDetailScrollTopVisibility();
});
</script>

<style scoped>
.inspector {
  container: inspector / inline-size;
  display: flex;
  min-height: 0;
  flex: 1;
  flex-direction: column;
}

.inspector-heading {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 1rem;
  padding-bottom: 1.125rem;
}

.inspector-grid {
  display: grid;
  flex: 1;
  align-items: start;
  grid-template-columns: minmax(20rem, 0.85fr) minmax(0, 1.4fr);
  gap: 1rem;
  min-height: 0;
}

.inspect-browser,
.inspect-detail {
  display: flex;
  min-width: 0;
  min-height: 0;
  flex-direction: column;
  overflow: hidden;
  border: 1px solid var(--border);
  border-radius: var(--radius);
  background: var(--card);
  box-shadow: var(--surface-shadow);
}

.inspect-filters {
  padding: 0.875rem;
}

.inspect-list-toolbar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 0.5rem;
  padding: 0.625rem 0.875rem;
  border-block: 1px solid var(--divider);
  color: var(--muted-foreground);
  font-size: 0.75rem;
}

.inspect-clear,
.inspect-copy:hover {
  color: var(--sidebar-primary);
}

.inspect-list {
  height: min(31rem, max(14rem, calc(100dvh - 22rem)));
  overflow-y: auto;
}

.inspect-list-grid {
  display: grid;
  align-items: center;
  gap: 0.5rem;
  padding-inline: 0.875rem;
}

.inspect-list-labels {
  height: 32px;
  background: var(--secondary);
  color: var(--muted-foreground);
  font-family: var(--font-mono);
  font-size: 0.625rem;
  letter-spacing: 0.035em;
  text-transform: uppercase;
}

.inspect-row {
  width: 100%;
  height: 42px;
  border-bottom: 1px solid var(--divider);
  font-size: 0.8125rem;
  text-align: left;
  transition: background-color 250ms;
}

.inspect-row:hover {
  background: var(--muted);
}

.inspect-row[data-new="true"] {
  background: color-mix(in srgb, var(--chart-3) 8%, var(--card));
}

.inspect-row[aria-selected="true"] {
  background: var(--sidebar-accent);
  box-shadow: inset 3px 0 var(--sidebar-primary);
}

.inspect-list:focus-visible,
.inspect-row:focus-visible,
.inspect-detail:focus-visible {
  outline: 2px solid var(--ring);
  outline-offset: -2px;
}

.inspect-metric {
  font-family: var(--font-mono);
  font-size: 0.6875rem;
  text-align: right;
  white-space: nowrap;
}

.inspect-status {
  display: inline-flex;
  align-items: center;
  width: fit-content;
  padding: 0.125rem 0.375rem;
  border-width: 1px;
  border-style: solid;
  border-radius: 4px;
  font: 500 0.6875rem/1.25 var(--font-mono);
}

.inspect-method {
  font: 600 0.6875rem/1.3 var(--font-mono);
}

.inspect-detail {
  --inspect-stacked: 0;
  scroll-margin-top: 1rem;
}

.inspect-detail-header {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 0.75rem;
  padding: 1rem 1.125rem;
}

.inspect-detail-title {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 0.5rem;
  min-width: 0;
}

.inspect-detail-title h2 {
  min-width: 0;
  color: var(--foreground);
  font: 600 1.2rem/1.25 var(--font-display);
  overflow-wrap: anywhere;
}

.inspect-detail-title .inspect-method {
  padding: 0.25rem 0.4rem;
  border: 1px solid var(--divider);
  border-radius: 4px;
  background: var(--secondary);
  color: var(--reference);
}

.inspect-details {
  display: flex;
  flex-wrap: wrap;
  gap: 0.75rem 1.25rem;
  padding: 0.75rem 1.125rem;
  border-block: 1px solid var(--divider);
  background: var(--secondary);
  font-size: 0.75rem;
}

.inspect-details > div {
  min-width: 0;
}

.inspect-details dt {
  margin-bottom: 0.25rem;
  color: var(--muted-foreground);
  font-size: 0.6875rem;
}

.inspect-copy {
  display: inline-flex;
  align-items: center;
  gap: 0.375rem;
  font: 400 0.75rem/1.4 var(--font-mono);
  overflow-wrap: anywhere;
}

.inspect-tabs {
  min-width: 0;
  gap: 0;
}

.inspect-tabs-list {
  justify-content: flex-start;
  gap: 1rem;
  width: 100%;
  min-height: 2.75rem;
  overflow-x: auto;
  padding: 0 1.125rem;
  border-bottom: 1px solid var(--divider);
  border-radius: 0;
  background: transparent;
}

.inspect-tabs-list :deep([role="tab"]) {
  height: 100%;
  flex: none;
  padding-inline: 0;
  border: 0;
  border-bottom: 2px solid transparent;
  border-radius: 0;
  color: var(--muted-foreground);
  box-shadow: none;
  font-size: 0.8125rem;
}

.inspect-tabs-list :deep([role="tab"][data-state="active"]) {
  border-bottom-color: var(--sidebar-primary);
  background: transparent;
  color: var(--sidebar-primary);
}

.inspect-tabs-list :deep([role="tab"]:focus-visible) {
  outline-offset: -2px;
}

.inspect-tabs > :deep([role="tabpanel"]) {
  min-width: 0;
  padding: 0.875rem 1.125rem 1rem;
}

.inspect-events {
  max-height: max(22rem, calc(100dvh - 20rem));
  overflow-y: auto;
}

.inspect-tabs > :deep([role="tabpanel"]:not(.inspect-tab-panel)) {
  height: max(22rem, calc(100dvh - 20rem));
}

.inspect-events-heading {
  display: flex;
  justify-content: space-between;
  align-items: center;
  gap: 0.5rem;
  padding-bottom: 0.625rem;
  color: var(--muted-foreground);
  font-size: 0.75rem;
}

.inspect-events-heading h3 {
  color: var(--foreground);
  font: 600 1rem/1.4 var(--font-display);
}

.inspect-event-list {
  border-top: 1px solid var(--divider);
}

.inspect-event {
  display: grid;
  grid-template-columns: 4.75rem minmax(0, 1fr);
  border-bottom: 1px solid var(--divider);
}

.inspect-event-offset {
  position: relative;
  align-self: stretch;
  margin-right: 0.875rem;
  padding-top: 0.825rem;
  border-right: 1px solid var(--divider);
  color: var(--muted-foreground);
  font: 500 0.6875rem/1 var(--font-mono);
  white-space: nowrap;
}

.inspect-event-offset::after {
  position: absolute;
  top: 0.9rem;
  right: -4px;
  width: 7px;
  height: 7px;
  border: 1px solid var(--muted-foreground);
  border-radius: 50%;
  background: var(--card);
  content: "";
}

.inspect-event > div:nth-child(2) {
  padding-block: 0.5rem;
}

.inspect-event-heading {
  display: flex;
  flex-wrap: wrap;
  align-items: baseline;
  gap: 0.375rem 0.625rem;
}

.inspect-event-kind {
  display: inline-flex;
  align-items: center;
  gap: 0.3rem;
  padding: 0.18rem 0.375rem;
  border-width: 1px;
  border-style: solid;
  border-radius: 4px;
  font-size: 0.6875rem;
  font-weight: 500;
  text-transform: capitalize;
}

.inspect-event-name {
  display: flex;
  flex: 1 1 9rem;
  align-items: baseline;
  gap: 0.5rem;
  min-width: 0;
}

.inspect-event-title,
.inspect-event-summary {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.inspect-event-title {
  flex: 0 1 auto;
  color: var(--foreground);
  font-size: 0.8125rem;
  font-weight: 500;
}

.inspect-event-summary {
  flex: 1 3 0;
  color: var(--muted-foreground);
  font-size: 0.75rem;
}

.inspect-query {
  background: var(--code-well);
}

.inspect-empty {
  display: grid;
  justify-items: center;
  gap: 0.625rem;
  padding: 4rem 1rem;
  color: var(--muted-foreground);
  font-size: 0.875rem;
  text-align: center;
}

.inspect-empty h2 {
  color: var(--foreground);
  font: 600 1.25rem/1.4 var(--font-display);
}

@container inspector (width < 49rem) {
  .inspector-grid {
    grid-template-columns: minmax(0, 1fr);
  }

  .inspect-list {
    height: auto;
    max-height: 17rem;
  }

  .inspect-detail {
    --inspect-stacked: 1;
  }

  .inspect-events {
    max-height: none;
  }
}

@container inspector (width < 24rem) {
  .inspect-list-grid {
    gap: 0.375rem;
    padding-inline: 0.625rem;
  }

  .inspect-event {
    grid-template-columns: 3.6rem minmax(0, 1fr);
  }

  .inspect-event-offset {
    margin-right: 0.5rem;
  }

  .inspect-event-name {
    display: block;
  }

  .inspect-event-title,
  .inspect-event-summary {
    display: block;
    overflow-wrap: anywhere;
    white-space: normal;
  }
}

@media (prefers-reduced-motion: reduce) {
  .inspect-row {
    transition: none;
  }
}
</style>
