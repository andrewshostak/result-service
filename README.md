# football-result-service

## General Info

The purpose of this service is to make the life of administrators of football sites easier. 
Instead of monitoring football matches and adding results manually, their apps can use the webhook to receive results automatically.
`result-service` is created for **prognoz** project ([web-app](https://github.com/andrewshostak/prognoz_web_app), [api](https://github.com/andrewshostak/prognoz_api)), but not restricted to only it. 
Feel free to use this service for your needs.

## Technical implementation

### Characters

(Integration with `prognoz` project as an example)

- Football Result Service / `result-service` - This service.
- Result Provider / `provider` - The source of the football match results.
- Prognoz API Server / `prognoz-api` - The service that wants to receive the results.
- Google Cloud Tasks / `cloud-tasks` - The service that schedules tasks to check match results and notify subscribers.

### Data persistence

`result-service` has a **relational database**. It is visually represented below:

```mermaid
erDiagram
    Team {
        Int id PK
        Date created_at
        Date updated_at
    }
    
    Alias {
        Int id PK
        Int team_id FK
        String alias UK 
        Date created_at
        Date updated_at
    }
    
    Match {
        Int id PK
        Int home_team_id FK
        Int away_team_id FK
        Date starts_at
        String result_status
        Int home_score
        Int away_score
        Date created_at
        Date updated_at
    }
    
    ProviderMatch {
        Int id PK
        Int match_id FK
        String provider
        String provider_match_id
        Date starts_at
        Int home_score
        Int away_score
        String provider_status
        String status
        Date created_at
        Date updated_at
    }
    
    Subscription {
        Int id PK
        String url UK
        Int match_id FK
        String key
        String status
        String subscriber_error
        Date notified_at
        Date created_at
        Date updated_at
    }
    
    ProviderTeam {
        Int id PK
        Int team_id FK
        String provider
        String provider_team_id
        Date created_at
        Date updated_at
    }
    
    CheckResultTask {
        Int id PK
        Int provider_match_id FK
        String name UK
        Int attempt_number
        Date execute_at
        Date created_at
        Date updated_at
    }
    
    Team ||--o{ Alias : has 
    Team ||--o{ Match : has
    Match ||--o{ ProviderMatch : has
    Match ||--o{ Subscription : has
    Team ||--o{ ProviderTeam : has
    ProviderMatch ||--|| CheckResultTask : has
```

Table names are pluralized. The tables `teams`, `aliases`, `provider-teams` are pre-filled with the data of the provider.

#### Description of possible match `result_status` values:

| `result_status` | Description                                                                                                               |
|-----------------|---------------------------------------------------------------------------------------------------------------------------|
| `pending`       | Match is created and at least one provider still has a result check scheduled.                                            |
| `resolved`      | A provider confidently reported the match as finished; `home_score`/`away_score` are set. First provider to resolve wins. |
| `cancelled`     | A provider confidently reported the match as cancelled. First provider to report it wins.                                 |
| `exhausted`     | Every provider has exhausted its retries without ever reaching a confident result.                                        |

Per-provider operational noise (API errors, scheduling errors, an individual provider giving up)
never bubbles up to `Match.result_status` - it only ever lives on that provider's own
`ProviderMatch`/`CheckResultTask` rows. `Match.result_status` is reconciled from all of a match's
`ProviderMatch` rows every time any one of them changes: the first provider to confidently resolve
or cancel the match wins permanently, and a later disagreeing provider is only logged, not acted on.

#### Description of possible subscription `subscription_status` values:

| `subscription_status` | Description                                                          |
|-----------------------|----------------------------------------------------------------------|
| `pending`             | Subscription is created, but match result is not yet received.       |
| `scheduling_error`    | Attempt to create a task was unsuccessful.                           |
| `successful`          | Subscriber successfully notified. Column `notified_at` gets a value. |
| `subscriber_error`    | Subscriber returned an error. Column `error` gets a value.           |

## Flow diagrams

### Overall

```mermaid
flowchart TD
    subgraph Group 1
        A[Create a match] --> B[Subscribe on result receiving]
    end

    subgraph Group 2
        C[Receive trigger to check match result] --> D[Notify subscribers]
    end

    E[Delete a subscription]

    B --> C
    B --> E
```

### Create a match

```mermaid
sequenceDiagram
participant API as prognoz-api
participant ResultService as result-service
participant Provider as provider
participant CloudTasks as cloud-tasks
API->>ResultService: Sends a request to create a match
Activate ResultService
ResultService->>ResultService: Gets team ids by aliases from the DB
ResultService->>ResultService: Gets match by team ids and starting time from the DB
alt match is found and a result check is already scheduled (status pending)
    ResultService-->>API: Returns match response
end
ResultService->>ResultService: Saves match with status exhausted (until proven otherwise)
ResultService->>+Provider: Requests match information
Provider-->>-ResultService: Returns the match
ResultService->>ResultService: Saves provider match to the DB
ResultService->>CloudTasks: Creates a task to check result with schedule-time (starting time + 115 minutes)
Activate CloudTasks
CloudTasks-->>ResultService: Returns task id
Deactivate CloudTasks
ResultService->>ResultService: Saves check result task to the DB
ResultService->>ResultService: Updates match status to pending
ResultService-->>API: Returns match response
Deactivate ResultService
```

### Subscribe on result receiving

```mermaid
sequenceDiagram
participant API as prognoz-api
participant ResultService as result-service
API->>ResultService: Sends a request to create subscription
Activate ResultService
ResultService->>ResultService: Gets match from the DB
alt Match result status is not pending
ResultService-->>API: Returns error
end
ResultService->>ResultService: Saves subscription to the DB
ResultService-->>API: Returns success
Deactivate ResultService
```

### Receive trigger to check match result

```mermaid
sequenceDiagram
    participant CloudTasks as cloud-tasks
    participant ResultService as result-service
    participant Provider as provider
    CloudTasks->>+ResultService: Sends a request to check provider match result
    ResultService->>+Provider: Requests match information
    Provider-->>-ResultService: Returns the match
    ResultService->>ResultService: Updates provider match data
    alt match is not yet ended
        ResultService->>CloudTasks: Creates a new task to check result with backoff
        ResultService-->>CloudTasks: Returns success
    end
    ResultService->>ResultService: Reconciles match status from all of its providers' data
    ResultService->>ResultService: Gets all subscriptions of the match from the DB
    loop Each subscription, once resolved
        ResultService->>CloudTasks: Create a task to notify subscriber
    end
    ResultService-->>-CloudTasks: Returns success
```

### Notify subscribers

```mermaid
sequenceDiagram
    participant CloudTasks as cloud-tasks
    participant ResultService as result-service
    participant API as prognoz-api
    CloudTasks->>+ResultService: Sends a request to notify subscriber
    ResultService->>ResultService: Gets a subscription and a match from the DB
    ResultService->>+API: Sends a request with the match result
    API-->>-ResultService: Returns success
    ResultService->>ResultService: Updates subscription status
    ResultService-->>-CloudTasks: Returns success
    
```

### Delete a subscription

```mermaid
sequenceDiagram
participant API as prognoz-api
participant ResultService as result-service
participant CloudTasks as cloud-tasks
API->>ResultService: Sends a request to remove subscription
Activate ResultService
ResultService->>ResultService: Checks that this is the last subscription for the match
ResultService->>CloudTasks: Sends a request to remove scheduled task
Activate CloudTasks
CloudTasks-->>ResultService: Returns success
Deactivate CloudTasks
ResultService->>ResultService: Removes match from DB (cascades the subscription, provider match and check-result task)
ResultService-->>API: Returns success
Deactivate ResultService
```

### Authorization

`prognoz-api` => `result-service`
1) A secret key is generated, hashed and set to env variables
2) `prognoz-api` attaches secret key to requests to `result-service`
3) `result-service` has a middleware that checks presence and validity of secret-key

`result-service` => `prognoz-api`
1) When `prognoz-api` creates a subscription it sends a secret-key
2) Secret-key is saved in `subscriptions` table for each subscription  
3) When `result-service` calls subscription `url` it attaches secret-key to the request

### Back-fill aliases data

To back-fill aliases data a separate command is created. The command description:
- Accepts dates as a parameter
- Command has predefined list of league and country names (for example: Premier League - Ukraine, La Liga - Spain, etc.)
- For each date param calls `fotmob-api`s `matches` endpoint
- Extracts team names from the matches list
- For each team the command does the next actions in database 
  - checks if `alias` already exists
  - if not, creates a `team`, `alias`, `provider_team` in transaction

## Commands

Run a particular functional test:
```
go test -v -count=1 -tags functional ./functionaltests/... -testify.m TestCreateMatch_ProviderAPIReturnsError
```

Run in detached mode:
```
TESTCONTAINERS_RYUK_DISABLED=true go test -v -count=1 -tags functional ./functionaltests/... -testify.m
```
