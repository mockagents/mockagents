# Mounted HTTP route catalog

Generated from adapter route literals and main/MCP/A2A mounting calls, including Chroma's composed path. This is the built-in route superset; [API documentation](../api.md) explains conditional mounts, bodies, errors, auth, and RPC methods. Management floors apply only in multi-tenant mode; `roleOpen` means any authenticated role except explicitly public probes. Provider routes allow anonymous access and optionally resolve valid MockAgents credentials. Standalone MCP/A2A listeners do not inherit the main server's middleware. `GET` ServeMux patterns also accept `HEAD`.

| Pattern | Surface / role floor | Handler | Source |
| --- | --- | --- | --- |
| `/healthz` | `auxiliary` | `inline handler` | [cmd/mockagents/mcp.go](../../../cmd/mockagents/mcp.go) |
| `/mcp` | `auxiliary` | `mcp.NewChaosHTTPHandler(streamable, faults)` | [cmd/mockagents/mcp.go](../../../cmd/mockagents/mcp.go) |
| `/mcp/events` | `auxiliary` | `mcp.NewEventStreamHandler(server)` | [cmd/mockagents/mcp.go](../../../cmd/mockagents/mcp.go) |
| `/mcp/notify` | `auxiliary` | `mcp.NewStreamableNotifyHandler(streamable)` | [cmd/mockagents/mcp.go](../../../cmd/mockagents/mcp.go) |
| `/mcp/response` | `auxiliary` | `mcp.NewResponseHandler(server)` | [cmd/mockagents/mcp.go](../../../cmd/mockagents/mcp.go) |
| `/mcp/roots` | `auxiliary` | `mcp.NewSendRequestHandler(server, "roots/list")` | [cmd/mockagents/mcp.go](../../../cmd/mockagents/mcp.go) |
| `/mcp/rpc` | `auxiliary` | `mcp.NewChaosHTTPHandler(mcp.NewHTTPHandler(server), faults)` | [cmd/mockagents/mcp.go](../../../cmd/mockagents/mcp.go) |
| `/mcp/sample` | `auxiliary` | `mcp.NewSendRequestHandler(server, "sampling/createMessage")` | [cmd/mockagents/mcp.go](../../../cmd/mockagents/mcp.go) |
| `GET /.well-known/agent-card.json` | `auxiliary` | `server.CardHandler()` | [cmd/mockagents/a2a.go](../../../cmd/mockagents/a2a.go) |
| `GET /.well-known/agent.json` | `auxiliary` | `server.CardHandler()` | [cmd/mockagents/a2a.go](../../../cmd/mockagents/a2a.go) |
| `GET /auth/callback` | `auxiliary` | `s.config.SSO.Callback` | [internal/server/server.go](../../../internal/server/server.go) |
| `GET /auth/login` | `auxiliary` | `s.config.SSO.Login` | [internal/server/server.go](../../../internal/server/server.go) |
| `GET /healthz` | `auxiliary` | `inline handler` | [cmd/mockagents/a2a.go](../../../cmd/mockagents/a2a.go) |
| `POST /` | `auxiliary` | `server.RPCHandler()` | [cmd/mockagents/a2a.go](../../../cmd/mockagents/a2a.go) |
| `POST /auth/logout` | `auxiliary` | `logout.Logout` | [internal/server/server.go](../../../internal/server/server.go) |
| `POST /v1/engines/process` | `auxiliary` | `s.handleProcessRequest` | [internal/server/server.go](../../../internal/server/server.go) |
| `DELETE /api/v1/agents/{name}` | `tenancy.RoleEditor` | `http.HandlerFunc(s.handlers.DeleteAgent)` | [internal/server/server.go](../../../internal/server/server.go) |
| `DELETE /api/v1/keys/{id}` | `tenancy.RoleAdmin` | `http.HandlerFunc(s.tenancyH.DeleteAPIKey)` | [internal/server/server.go](../../../internal/server/server.go) |
| `DELETE /api/v1/logs` | `tenancy.RoleAdmin` | `http.HandlerFunc(logHandlers.DeleteLogs)` | [internal/server/server.go](../../../internal/server/server.go) |
| `DELETE /api/v1/tenants/{id}` | `tenancy.RolePlatform` | `http.HandlerFunc(s.tenancyH.DeleteTenant)` | [internal/server/server.go](../../../internal/server/server.go) |
| `GET /api/v1/agents` | `roleOpen` | `http.HandlerFunc(s.handlers.ListAgents)` | [internal/server/server.go](../../../internal/server/server.go) |
| `GET /api/v1/agents/{name}` | `roleOpen` | `http.HandlerFunc(s.handlers.GetAgent)` | [internal/server/server.go](../../../internal/server/server.go) |
| `GET /api/v1/audit` | `tenancy.RoleAdmin` | `http.HandlerFunc(s.auditH.ListEvents)` | [internal/server/server.go](../../../internal/server/server.go) |
| `GET /api/v1/costs` | `tenancy.RoleViewer` | `http.HandlerFunc(costsH.ListCosts)` | [internal/server/server.go](../../../internal/server/server.go) |
| `GET /api/v1/health` | `roleOpen` | `http.HandlerFunc(s.handlers.HealthCheck)` | [internal/server/server.go](../../../internal/server/server.go) |
| `GET /api/v1/identity` | `roleOpen` | `http.HandlerFunc(s.Identity)` | [internal/server/server.go](../../../internal/server/server.go) |
| `GET /api/v1/logs` | `roleOpen` | `http.HandlerFunc(logHandlers.ListLogs)` | [internal/server/server.go](../../../internal/server/server.go) |
| `GET /api/v1/logs/stream` | `roleOpen` | `http.HandlerFunc(logHandlers.StreamLogs)` | [internal/server/server.go](../../../internal/server/server.go) |
| `GET /api/v1/logs/stream/metrics` | `tenancy.RoleAdmin` | `http.HandlerFunc(logHandlers.StreamMetrics)` | [internal/server/server.go](../../../internal/server/server.go) |
| `GET /api/v1/logs/{id}` | `roleOpen` | `http.HandlerFunc(logHandlers.GetLog)` | [internal/server/server.go](../../../internal/server/server.go) |
| `GET /api/v1/pipelines` | `tenancy.RoleViewer` | `http.HandlerFunc(pipelineH.ListPipelines)` | [internal/server/server.go](../../../internal/server/server.go) |
| `GET /api/v1/pipelines/{name}` | `tenancy.RoleViewer` | `http.HandlerFunc(pipelineH.GetPipeline)` | [internal/server/server.go](../../../internal/server/server.go) |
| `GET /api/v1/quota` | `tenancy.RoleViewer` | `http.HandlerFunc(quotaH.GetQuota)` | [internal/server/server.go](../../../internal/server/server.go) |
| `GET /api/v1/ready` | `roleOpen` | `http.HandlerFunc(s.readinessHandlers().Ready)` | [internal/server/server.go](../../../internal/server/server.go) |
| `GET /api/v1/tenants` | `tenancy.RolePlatform` | `http.HandlerFunc(s.tenancyH.ListTenants)` | [internal/server/server.go](../../../internal/server/server.go) |
| `GET /api/v1/tenants/{id}/keys` | `tenancy.RoleEditor` | `http.HandlerFunc(s.tenancyH.ListAPIKeys)` | [internal/server/server.go](../../../internal/server/server.go) |
| `GET /metrics` | `tenancy.RolePlatform` | `MetricsHandler(s.config.Metrics)` | [internal/server/server.go](../../../internal/server/server.go) |
| `PATCH /api/v1/keys/{id}` | `tenancy.RoleAdmin` | `http.HandlerFunc(s.tenancyH.UpdateAPIKeyRole)` | [internal/server/server.go](../../../internal/server/server.go) |
| `POST /api/v1/agents` | `tenancy.RoleEditor` | `http.HandlerFunc(s.handlers.CreateAgent)` | [internal/server/server.go](../../../internal/server/server.go) |
| `POST /api/v1/agents/{name}/reload` | `tenancy.RoleEditor` | `http.HandlerFunc(s.handlers.ReloadAgent)` | [internal/server/server.go](../../../internal/server/server.go) |
| `POST /api/v1/config/validate` | `tenancy.RoleEditor` | `validateH` | [internal/server/server.go](../../../internal/server/server.go) |
| `POST /api/v1/keys/me/burn` | `tenancy.RoleViewer` | `http.HandlerFunc(s.tenancyH.BurnMyAPIKey)` | [internal/server/server.go](../../../internal/server/server.go) |
| `POST /api/v1/keys/me/rotate` | `tenancy.RoleViewer` | `http.HandlerFunc(s.tenancyH.RotateMyAPIKey)` | [internal/server/server.go](../../../internal/server/server.go) |
| `POST /api/v1/keys/{id}/rotate` | `tenancy.RoleAdmin` | `http.HandlerFunc(s.tenancyH.RotateAPIKey)` | [internal/server/server.go](../../../internal/server/server.go) |
| `POST /api/v1/pipelines/{name}/run` | `tenancy.RoleViewer` | `http.HandlerFunc(pipelineH.RunPipeline)` | [internal/server/server.go](../../../internal/server/server.go) |
| `POST /api/v1/tenants` | `tenancy.RolePlatform` | `http.HandlerFunc(s.tenancyH.CreateTenant)` | [internal/server/server.go](../../../internal/server/server.go) |
| `POST /api/v1/tenants/{id}/keys` | `tenancy.RoleAdmin` | `http.HandlerFunc(s.tenancyH.CreateAPIKey)` | [internal/server/server.go](../../../internal/server/server.go) |
| `POST /api/v1/tenants/{id}/keys/rotate` | `tenancy.RoleAdmin` | `http.HandlerFunc(s.tenancyH.BulkRotateTenantKeys)` | [internal/server/server.go](../../../internal/server/server.go) |
| `PUT /api/v1/agents/{name}` | `tenancy.RoleEditor` | `http.HandlerFunc(s.handlers.PutAgent)` | [internal/server/server.go](../../../internal/server/server.go) |
| `PUT /api/v1/pipelines/{name}` | `tenancy.RolePlatform` | `http.HandlerFunc(pipelineH.UpdatePipeline)` | [internal/server/server.go](../../../internal/server/server.go) |
| `PUT /api/v1/tenants/{id}/quota` | `tenancy.RolePlatform` | `http.HandlerFunc(quotaH.SetTenantQuota)` | [internal/server/server.go](../../../internal/server/server.go) |
| `DELETE /api/v2/tenants/{tenant}/databases/{database}/collections/{collection}` | `provider` | `h.DeleteCollection` | [internal/adapter/chroma.go](../../../internal/adapter/chroma.go) |
| `DELETE /collections/{collection}` | `provider` | `h.DeleteCollection` | [internal/adapter/qdrant.go](../../../internal/adapter/qdrant.go) |
| `DELETE /v1/conversations/{id}` | `provider` | `h.HandleDelete` | [internal/adapter/conversations.go](../../../internal/adapter/conversations.go) |
| `DELETE /v1/conversations/{id}/items/{item_id}` | `provider` | `h.HandleDeleteItem` | [internal/adapter/conversations.go](../../../internal/adapter/conversations.go) |
| `DELETE /v1/files/{id}` | `provider` | `h.HandleDelete` | [internal/adapter/files.go](../../../internal/adapter/files.go) |
| `DELETE /v1/messages/batches/{id}` | `provider` | `h.HandleDelete` | [internal/adapter/anthropic_batches.go](../../../internal/adapter/anthropic_batches.go) |
| `GET /api/v2/heartbeat` | `provider` | `h.Heartbeat` | [internal/adapter/chroma.go](../../../internal/adapter/chroma.go) |
| `GET /api/v2/tenants/{tenant}/databases/{database}/collections` | `provider` | `h.ListCollections` | [internal/adapter/chroma.go](../../../internal/adapter/chroma.go) |
| `GET /api/v2/tenants/{tenant}/databases/{database}/collections/{collection}` | `provider` | `h.GetCollection` | [internal/adapter/chroma.go](../../../internal/adapter/chroma.go) |
| `GET /api/v2/tenants/{tenant}/databases/{database}/collections/{collection}/count` | `provider` | `h.Count` | [internal/adapter/chroma.go](../../../internal/adapter/chroma.go) |
| `GET /api/v2/tenants/{tenant}/databases/{database}/collections_count` | `provider` | `h.CountCollections` | [internal/adapter/chroma.go](../../../internal/adapter/chroma.go) |
| `GET /collections/{collection}` | `provider` | `h.GetCollection` | [internal/adapter/qdrant.go](../../../internal/adapter/qdrant.go) |
| `GET /pinecone/{index}/vectors/fetch` | `provider` | `reservedResult(h.Fetch)` | [internal/adapter/pinecone.go](../../../internal/adapter/pinecone.go) |
| `GET /v1/batches` | `provider` | `reservedResult(h.HandleList)` | [internal/adapter/batches.go](../../../internal/adapter/batches.go) |
| `GET /v1/batches/{id}` | `provider` | `reservedResult(h.HandleRetrieve)` | [internal/adapter/batches.go](../../../internal/adapter/batches.go) |
| `GET /v1/conversations/{id}` | `provider` | `reservedResult(h.HandleRetrieve)` | [internal/adapter/conversations.go](../../../internal/adapter/conversations.go) |
| `GET /v1/conversations/{id}/items` | `provider` | `reservedResult(h.HandleListItems)` | [internal/adapter/conversations.go](../../../internal/adapter/conversations.go) |
| `GET /v1/conversations/{id}/items/{item_id}` | `provider` | `reservedResult(h.HandleGetItem)` | [internal/adapter/conversations.go](../../../internal/adapter/conversations.go) |
| `GET /v1/files` | `provider` | `h.HandleList` | [internal/adapter/files.go](../../../internal/adapter/files.go) |
| `GET /v1/files/{id}` | `provider` | `h.HandleRetrieve` | [internal/adapter/files.go](../../../internal/adapter/files.go) |
| `GET /v1/files/{id}/content` | `provider` | `h.HandleContent` | [internal/adapter/files.go](../../../internal/adapter/files.go) |
| `GET /v1/messages/batches` | `provider` | `h.HandleList` | [internal/adapter/anthropic_batches.go](../../../internal/adapter/anthropic_batches.go) |
| `GET /v1/messages/batches/{id}` | `provider` | `h.HandleRetrieve` | [internal/adapter/anthropic_batches.go](../../../internal/adapter/anthropic_batches.go) |
| `GET /v1/messages/batches/{id}/results` | `provider` | `reservedResults` | [internal/adapter/anthropic_batches.go](../../../internal/adapter/anthropic_batches.go) |
| `GET /v1/models` | `provider` | `h.HandleModels` | [internal/adapter/openai.go](../../../internal/adapter/openai.go) |
| `GET /v1/realtime` | `provider` | `h.HandleConnect` | [internal/adapter/realtime.go](../../../internal/adapter/realtime.go) |
| `POST /api/chat` | `provider` | `h.HandleChat` | [internal/adapter/ollama.go](../../../internal/adapter/ollama.go) |
| `POST /api/v2/tenants/{tenant}/databases/{database}/collections` | `provider` | `reserved(h.CreateCollection)` | [internal/adapter/chroma.go](../../../internal/adapter/chroma.go) |
| `POST /api/v2/tenants/{tenant}/databases/{database}/collections/{collection}/add` | `provider` | `reserved(h.Add)` | [internal/adapter/chroma.go](../../../internal/adapter/chroma.go) |
| `POST /api/v2/tenants/{tenant}/databases/{database}/collections/{collection}/delete` | `provider` | `reserved(h.Delete)` | [internal/adapter/chroma.go](../../../internal/adapter/chroma.go) |
| `POST /api/v2/tenants/{tenant}/databases/{database}/collections/{collection}/get` | `provider` | `reservedResult(h.Get)` | [internal/adapter/chroma.go](../../../internal/adapter/chroma.go) |
| `POST /api/v2/tenants/{tenant}/databases/{database}/collections/{collection}/query` | `provider` | `reservedResult(h.Query)` | [internal/adapter/chroma.go](../../../internal/adapter/chroma.go) |
| `POST /api/v2/tenants/{tenant}/databases/{database}/collections/{collection}/upsert` | `provider` | `reserved(h.Upsert)` | [internal/adapter/chroma.go](../../../internal/adapter/chroma.go) |
| `POST /collections/{collection}/points` | `provider` | `reservedResult(h.FetchPoints)` | [internal/adapter/qdrant.go](../../../internal/adapter/qdrant.go) |
| `POST /collections/{collection}/points/delete` | `provider` | `reserved(h.DeletePoints)` | [internal/adapter/qdrant.go](../../../internal/adapter/qdrant.go) |
| `POST /collections/{collection}/points/search` | `provider` | `reservedResult(h.SearchPoints)` | [internal/adapter/qdrant.go](../../../internal/adapter/qdrant.go) |
| `POST /model/{modelId}/converse` | `provider` | `h.HandleConverse` | [internal/adapter/bedrock.go](../../../internal/adapter/bedrock.go) |
| `POST /model/{modelId}/converse-stream` | `provider` | `h.HandleConverseStream` | [internal/adapter/bedrock.go](../../../internal/adapter/bedrock.go) |
| `POST /openai/deployments/{deployment}/chat/completions` | `provider` | `h.handleDeploymentChat` | [internal/adapter/azure.go](../../../internal/adapter/azure.go) |
| `POST /openai/deployments/{deployment}/embeddings` | `provider` | `h.handleDeploymentEmbeddings` | [internal/adapter/azure.go](../../../internal/adapter/azure.go) |
| `POST /openai/v1/chat/completions` | `provider` | `h.Chat.HandleChatCompletions` | [internal/adapter/azure.go](../../../internal/adapter/azure.go) |
| `POST /openai/v1/embeddings` | `provider` | `h.Embeddings.HandleEmbeddings` | [internal/adapter/azure.go](../../../internal/adapter/azure.go) |
| `POST /pinecone/{index}/describe_index_stats` | `provider` | `h.DescribeIndexStats` | [internal/adapter/pinecone.go](../../../internal/adapter/pinecone.go) |
| `POST /pinecone/{index}/query` | `provider` | `reservedResult(h.Query)` | [internal/adapter/pinecone.go](../../../internal/adapter/pinecone.go) |
| `POST /pinecone/{index}/vectors/delete` | `provider` | `reserved(h.Delete)` | [internal/adapter/pinecone.go](../../../internal/adapter/pinecone.go) |
| `POST /pinecone/{index}/vectors/upsert` | `provider` | `reserved(h.Upsert)` | [internal/adapter/pinecone.go](../../../internal/adapter/pinecone.go) |
| `POST /search` | `provider` | `h.Search` | [internal/adapter/tavily_search.go](../../../internal/adapter/tavily_search.go) |
| `POST /v1/batches` | `provider` | `withInFlightBudget( h.files.budget, maxDecodeBodyBytes, writeRetentionError, h.HandleCreate, )` | [internal/adapter/batches.go](../../../internal/adapter/batches.go) |
| `POST /v1/batches/{id}/cancel` | `provider` | `h.HandleCancel` | [internal/adapter/batches.go](../../../internal/adapter/batches.go) |
| `POST /v1/chat/completions` | `provider` | `h.HandleChatCompletions` | [internal/adapter/openai.go](../../../internal/adapter/openai.go) |
| `POST /v1/conversations` | `provider` | `reserved(h.HandleCreate)` | [internal/adapter/conversations.go](../../../internal/adapter/conversations.go) |
| `POST /v1/conversations/{id}` | `provider` | `reserved(h.HandleUpdate)` | [internal/adapter/conversations.go](../../../internal/adapter/conversations.go) |
| `POST /v1/conversations/{id}/items` | `provider` | `reserved(h.HandleCreateItems)` | [internal/adapter/conversations.go](../../../internal/adapter/conversations.go) |
| `POST /v1/embeddings` | `provider` | `h.HandleEmbeddings` | [internal/adapter/embeddings.go](../../../internal/adapter/embeddings.go) |
| `POST /v1/files` | `provider` | `withInFlightBudgetFactor( h.store.budget, maxFileBytes+(1<<20), 0, 2, writeRetentionError, h.HandleUpload, )` | [internal/adapter/files.go](../../../internal/adapter/files.go) |
| `POST /v1/messages` | `provider` | `h.HandleMessages` | [internal/adapter/anthropic.go](../../../internal/adapter/anthropic.go) |
| `POST /v1/messages/batches` | `provider` | `inline handler` | [internal/adapter/anthropic_batches.go](../../../internal/adapter/anthropic_batches.go) |
| `POST /v1/messages/batches/{id}/cancel` | `provider` | `h.HandleCancel` | [internal/adapter/anthropic_batches.go](../../../internal/adapter/anthropic_batches.go) |
| `POST /v1/messages/count_tokens` | `provider` | `h.HandleCountTokens` | [internal/adapter/anthropic.go](../../../internal/adapter/anthropic.go) |
| `POST /v1/models/{modelmethod}` | `provider` | `h.HandleGenerate` | [internal/adapter/gemini.go](../../../internal/adapter/gemini.go) |
| `POST /v1/moderations` | `provider` | `h.HandleModerations` | [internal/adapter/moderations.go](../../../internal/adapter/moderations.go) |
| `POST /v1/realtime/client_secrets` | `provider` | `h.HandleClientSecret` | [internal/adapter/realtime.go](../../../internal/adapter/realtime.go) |
| `POST /v1/realtime/sessions` | `provider` | `h.HandleLegacySession` | [internal/adapter/realtime.go](../../../internal/adapter/realtime.go) |
| `POST /v1/responses` | `provider` | `withInFlightBudget( h.store.budget, maxDecodeBodyBytes, writeRetentionError, h.HandleResponses, )` | [internal/adapter/responses.go](../../../internal/adapter/responses.go) |
| `POST /v1beta/models/{modelmethod}` | `provider` | `h.HandleGenerate` | [internal/adapter/gemini.go](../../../internal/adapter/gemini.go) |
| `POST /v2/rerank` | `provider` | `h.Rerank` | [internal/adapter/cohere_rerank.go](../../../internal/adapter/cohere_rerank.go) |
| `PUT /collections/{collection}` | `provider` | `reserved(h.CreateCollection)` | [internal/adapter/qdrant.go](../../../internal/adapter/qdrant.go) |
| `PUT /collections/{collection}/points` | `provider` | `reserved(h.UpsertPoints)` | [internal/adapter/qdrant.go](../../../internal/adapter/qdrant.go) |
