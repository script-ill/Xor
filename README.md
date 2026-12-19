# XOR — Autonomous Security Intelligence

\<p align="center">
&#x20; \<strong>AI-Powered Autonomous Penetration Testing Engine\</strong>
\</p>

\<p align="center">   \<em>Think. Analyze. Test. Secure.\</em> \</p>

\<p align="center">   \<img src="internal/web/asset/xor-logo.png" alt="XOR Logo" width="180"> \</p>

\<p align="center">   \<img src="[https://img.shields.io/badge/Language-Go-00ADD8?style=for-the-badge&logo=go](https://img.shields.io/badge/Language-Go-00ADD8?style=for-the-badge\&logo=go)" alt="Go">   \<img src="[https://img.shields.io/badge/AI-Powered-7B61FF?style=for-the-badge](https://img.shields.io/badge/AI-Powered-7B61FF?style=for-the-badge)" alt="AI Powered">   \<img src="[https://img.shields.io/badge/Database-PostgreSQL-4169E1?style=for-the-badge&logo=postgresql](https://img.shields.io/badge/Database-PostgreSQL-4169E1?style=for-the-badge\&logo=postgresql)" alt="PostgreSQL">   \<img src="[https://img.shields.io/badge/License-MIT-green?style=for-the-badge](https://img.shields.io/badge/License-MIT-green?style=for-the-badge)" alt="MIT License"> \</p>

---

\<p align="center">   \<img src="internal/web/asset/dashboard.png" alt="XOR Logo" width="180"> \</p>

## Overview

**XOR** is an AI-powered, Go-based autonomous penetration-testing engine designed to assist security researchers and authorized security professionals in planning, managing, and executing security assessments.

XOR combines Large Language Models (LLMs), security tools, task orchestration, a guarded execution engine, and a web-based dashboard to provide an integrated security-testing environment.

Instead of relying entirely on manual command execution, XOR uses an AI-driven workflow to help analyze objectives, coordinate testing tasks, and organize assessment results.

The project is designed with extensibility, human oversight, and responsible security testing in mind.

> XOR is a security research and assessment tool. It must only be used on systems you own or have explicit permission to test.

## Key Features

### 1. AI-Powered Security Intelligence

- Integrates with multiple Large Language Model providers.
- Uses AI to assist with security assessment planning and analysis.
- Supports configurable models and API credentials.
- Supports cloud-based and locally hosted model providers.

### 2. Multiple AI Providers

XOR supports the following providers:

| Provider        | Support   |
| --------------- | --------- |
| Anthropic       | Supported |
| OpenAI          | Supported |
| Google Gemini   | Supported |
| Groq            | Supported |
| DeepSeek        | Supported |
| OpenRouter      | Supported |
| Mistral         | Supported |
| Together AI     | Supported |
| xAI             | Supported |
| Ollama          | Supported |
| Custom provider | Supported |

Provider availability, model access, API limits, and pricing depend on the provider's own service.

\<p align="center">   \<img src="internal/web/asset/provider.png" alt="XOR Logo" width="180"> \</p>

### 3. Autonomous Task Management

- Create security assessment operations.
- Define assessment names and objectives.
- Configure execution budgets.
- Track task status and progress.
- Review previous operations.
- Monitor task execution through the dashboard.

### 4. Guarded Execution and Human Oversight

- Guarded execution through the XOR engine.
- Human approval workflow for actions requiring authorization.
- Approve or deny pending requests.
- Separate task execution from approval decisions.

### 5. Security Assessment Results

- Findings API for assessment results.
- Evidence API for collected assessment evidence.
- Task history and status tracking.
- Event streaming for live task updates.

### 6. Web-Based Dashboard

XOR includes an embedded web dashboard for managing the engine.

Dashboard capabilities include:

- Dashboard overview and statistics.
- Pentest operation management.
- Recent operation history.
- Approval management.
- AI provider configuration guidance.
- Local dashboard preferences.
- Engine connection status.
- Live task event monitoring.

### 7. PostgreSQL Database

- PostgreSQL-backed persistent storage.
- Database connection through a configurable DSN.
- Automatic database migrations during startup.
- Persistent task and assessment data.

### 8. Go-Based Architecture

- Built with Go.
- Modular internal packages.
- Embedded web interface.
- HTTP API.
- Extensible LLM integration.
- Designed for maintainability and future expansion.

---

## Architecture

XOR uses a modular architecture that separates its major responsibilities.

```text
                 XOR
                  |
       +----------+----------+
       |                     |
   CLI Interface        Web Dashboard
       |                     |
       +----------+----------+
                  |
             HTTP Server
                  |
       +----------+----------+
       |          |          |
     Engine      LLM       Store
       |          |          |
     Guard     Providers  PostgreSQL
       |
     Tools
       |
   Assessment
   Operations
```

### Project Structure

```text
xor/
├── cmd/
│   └── xor/
│       └── main.go
│
├── internal/
│   ├── cli/
│   │   └── root.go
│   │
│   ├── engine/
│   │
│   ├── llm/
│   │
│   ├── server/
│   │   ├── server.go
│   │   └── sse.go
│   │
│   ├── store/
│   │   ├── migrations/
│   │   └── store.go
│   │
│   ├── tools/
│   │
│   └── web/
│       ├── web.go
│       ├── index.html
│       └── asset/
│
├── go.mod
├── go.sum
├── README.md
└── LICENSE
```

**Main components:**

- `cmd/xor`: Application entry point.
- `internal/cli`: Command-line interface and configuration.
- `internal/engine`: Task execution and orchestration.
- `internal/llm`: AI provider integrations.
- `internal/server`: HTTP API and event streaming.
- `internal/store`: PostgreSQL persistence and migrations.
- `internal/tools`: Security tool integration.
- `internal/web`: Embedded web dashboard.

---

## Requirements

Before installing XOR, make sure you have:

| Requirement                | Purpose                               |
| -------------------------- | ------------------------------------- |
| Go 1.23+                   | Build and run XOR                     |
| PostgreSQL                 | Persistent database                   |
| Git                        | Clone the repository                  |
| Linux / macOS              | Development and execution environment |
| LLM API key or local model | AI functionality                      |

**Recommended:**

- A stable internet connection for cloud-based AI providers.
- Sufficient memory and storage for your selected models and assessment workload.
- Security tools required by your chosen assessment workflow.

---

## Installation

### 1. Clone the repository

```bash
git clone https://github.com/script-ill/xor.git
```

### 2. Enter the project directory

```bash
cd xor
```

### 3. Install dependencies

```bash
go mod download
```

### 4. Configure PostgreSQL

Make sure PostgreSQL is installed and running.

Create a database and user:

```bash
sudo -u postgres psql
```

Execute:

```sql
CREATE ROLE xor_user WITH LOGIN PASSWORD 'CHANGE_THIS_PASSWORD';
CREATE DATABASE xor OWNER xor_user;
\q
```

### 5. Configure the database connection

```bash
export XOR_DSN='postgres://xor_user:CHANGE_THIS_PASSWORD@127.0.0.1:5432/xor?sslmode=disable'
```

Replace the example password with your own strong database password.

### 6. Build XOR

```bash
go build -o xor ./cmd/xor
```

### 7. Start the engine

```bash
./xor serve
```

The server initializes the database migrations and starts the web service.

### 8. Open the dashboard

Visit:

```text
http://127.0.0.1:8787
```

---

## AI Provider Configuration

XOR supports provider configuration through environment variables or CLI options.

### Environment variables

```bash
export XOR_LLM_PROVIDER=gemini
export XOR_LLM_MODEL='YOUR_MODEL_NAME'
export XOR_LLM_API_KEY='YOUR_API_KEY'
```

Configure your preferred provider and a model available to your account.

### CLI configuration

XOR also supports:

```text
--llm
--model
--api-key
--db
```

Example:

```bash
./xor serve \
  --llm gemini \
  --model YOUR_MODEL_NAME \
  --api-key YOUR_API_KEY \
  --db "$XOR_DSN"
```

**Security note:** Never commit API keys, database passwords, or other secrets to GitHub. Use environment variables or another secure secret-management method.

The dashboard's API configuration page generates a terminal configuration command. Credentials are loaded when the server starts, so restart XOR after changing them.

---

## Usage

### Start XOR

```bash
./xor serve
```

### Access the web dashboard

```text
http://127.0.0.1:8787
```

### Create a security assessment

\<p align="center">   \<img src="internal/web/asset/operations.png" alt="XOR Logo" width="180"> \</p>

From the dashboard:

1. Open **Pentest Operations** or the Quick Start section.
2. Enter an operation name.
3. Define the assessment objective.
4. Provide the target or organization details as appropriate.
5. Configure execution budgets.
6. Create the operation.
7. Monitor its status and review approval requests.

Only enter targets that you are authorized to assess.

### Monitor operations

Use the dashboard to:

- View active and completed tasks.
- Track execution progress.
- Review task history.
- Monitor approval requests.
- Inspect available findings and evidence.

---

## HTTP API

XOR exposes HTTP endpoints for dashboard and application integration.

| Method | Endpoint                     | Description                  |
| ------ | ---------------------------- | ---------------------------- |
| GET    | `/health`                    | Engine health check          |
| GET    | `/api/tasks`                 | List assessment tasks        |
| POST   | `/api/tasks`                 | Create a task                |
| POST   | `/api/tasks/{id}/run`        | Start a task                 |
| GET    | `/api/tasks/{id}/events`     | Retrieve task events         |
| GET    | `/api/tasks/{id}/events/sse` | Stream task events           |
| GET    | `/api/approvals`             | List approval requests       |
| POST   | `/api/approvals/{id}/decide` | Approve or deny an action    |
| GET    | `/api/findings`              | Retrieve findings            |
| GET    | `/api/evidence`              | Retrieve assessment evidence |

### Health check example

```bash
curl http://127.0.0.1:8787/health
```

Expected response:

```json
{
  "status": "ok"
}
```

---

## Security and Responsible Use

XOR is intended for authorized security research, testing, and assessment.

Users are responsible for ensuring that they have appropriate authorization before running assessments.

Important considerations:

- Never test systems without permission.
- Review approval requests before authorizing actions.
- Validate AI-generated recommendations and findings.
- Protect API credentials and database passwords.
- Secure the server before exposing it beyond localhost.
- Do not treat automated findings as confirmed vulnerabilities without human verification.

**AI-generated output is not a substitute for professional security analysis.**

---

## Roadmap

Planned development directions include:

- [ ] Expanded security tool integrations.
- [ ] Improved assessment planning and orchestration.
- [ ] More advanced findings and evidence management.
- [ ] Enhanced reporting and export capabilities.
- [ ] Expanded dashboard analytics.
- [ ] Additional AI provider integrations.
- [ ] Improved execution policies and approval controls.
- [ ] Further testing, optimization, and documentation.

Roadmap items are development goals and are not necessarily available in the current release.

---

## Contributing

Contributions, ideas, bug reports, and suggestions are welcome.

To contribute:

1. Fork the repository.
2. Create a feature branch.
3. Make your changes.
4. Test your changes.
5. Submit a pull request.

Please keep contributions focused, documented, and consistent with the existing architecture.

---

## License

XOR is released under the **MIT License**.

You are free to use, copy, modify, merge, publish, distribute, sublicense, and sell copies of the software, subject to the conditions of the MIT License.

See the [LICENSE](LICENSE) file for the complete license text.

---

## Author

**Imin**

GitHub: [@script-ill](https://github.com/script-ill)

Project: [XOR](https://github.com/script-ill/xor)

---

\<p align="center">   \<strong>XOR — Autonomous Security Intelligence\</strong>   \<br>   \<em>Think beyond traditional security testing.\</em> \</p>

\<p align="center">   Built for security research. Designed for responsible innovation. \</p>

