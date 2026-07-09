# Implementation Plan Extract: Vehicle Telemetry SaaS Platform

## 1. Product Summary

Build a multi-tenant vehicle telemetry SaaS platform for managing fleets, vehicles, MC105 telemetry devices, subscriptions, live tracking, live video streaming, offline video playback, notifications, and administrative operations.

The system has three primary client applications:

* Admin Portal: Svelte / SvelteKit
* Customer Portal: Svelte / SvelteKit
* Customer Mobile App: Flutter

Backend services are written in Go.

The ingestion architecture uses a database-first gateway pattern:

```text
MC105 Device
  → Go Device Gateway
  → Gateway Database
  → Debezium CDC
  → NATS JetStream
  → Processing Services
```

The Device Gateway stores raw and normalized telemetry in the database. Debezium captures DB changes and publishes them into NATS JetStream for downstream services.

---

## 2. Target Technology Stack

### Frontend

```text
Admin Portal: SvelteKit
Customer Portal: SvelteKit
Mobile App: Flutter
```

### Backend

```text
Language: Go
API Framework: Chi or Gin
Database: PostgreSQL
DB Access: pgx + sqlc
CDC: Debezium
Message Broker: NATS JetStream
Object Storage: S3-compatible storage
Authentication: OIDC / JWT
Authorization: RBAC + tenant isolation
Containerization: Docker
Deployment: Kubernetes-ready
```

---

## 3. Core Backend Services

### 3.1 Device Gateway Service

Language: Go

Purpose:

* Accept device connections
* Decode MC105 protocol messages
* Store raw payloads
* Store normalized telemetry records
* Track device sessions
* Send acknowledgements to devices
* Dispatch commands to devices
* Store command responses

Responsibilities:

* Device authentication / identification
* TCP/HTTP protocol handling
* Message parsing
* Raw message persistence
* Normalized event persistence
* Command dispatch
* Device session management
* Online/offline tracking

The gateway should not directly call business processing services.

Correct flow:

```text
Device sends packet
  → Gateway decodes packet
  → Gateway stores raw and normalized records
  → Debezium captures DB changes
  → NATS JetStream publishes event
  → Processing services consume event
```

---

### 3.2 Tracking Service

Language: Go

Consumes:

```text
telemetry.position.created
telemetry.status.created
```

Responsibilities:

* Maintain latest vehicle location
* Build route history
* Detect trips
* Detect stops
* Detect idle periods
* Calculate distance travelled
* Provide tracking APIs for customer portal and mobile app

---

### 3.3 Alert Service

Language: Go

Consumes:

```text
telemetry.position.created
telemetry.alarm.created
telemetry.status.created
telemetry.ai_event.created
```

Responsibilities:

* Overspeed alerts
* Ignition on/off alerts
* SOS alerts
* Device offline alerts
* GPS lost alerts
* 4G disconnected alerts
* ADAS/DMS alerts
* Notification rule matching
* Alert lifecycle management

---

### 3.4 Video Service

Language: Go

Responsibilities:

* Start live stream
* Stop live stream
* Select camera channel
* Request historical playback
* Request video download
* Manage event video metadata
* Store cloud clip metadata
* Enforce subscription rules for video features

Video-related commands should be written to the command table, consumed by the gateway command dispatcher, and sent to the device.

---

### 3.5 Device Health Service

Language: Go

Consumes:

```text
telemetry.status.created
telemetry.position.created
device.command.response.created
```

Responsibilities:

* Track device online/offline state
* Track GPS signal state
* Track 4G/network state
* Track recording status
* Track TF card/storage state
* Track firmware version
* Maintain latest device health snapshot

---

### 3.6 Subscription Service

Language: Go

Responsibilities:

* Manage plans
* Manage subscription entitlements
* Enforce feature access
* Enforce vehicle/device limits
* Enforce video playback/download limits
* Enforce retention limits
* Provide entitlement checks to APIs and services

Example entitlements:

```text
gps_tracking
live_streaming
video_playback
video_download
ai_alerts
notifications
api_access
custom_peripherals
max_vehicles
max_devices
retention_days
max_camera_channels
```

---

### 3.7 Notification Service

Language: Go

Consumes:

```text
alert.created
notification.requested
```

Responsibilities:

* Send email notifications
* Send SMS notifications
* Send push notifications
* Support WhatsApp later
* Track delivery status
* Apply notification limits by subscription

---

### 3.8 Admin API / BFF

Language: Go

Used by:

```text
Admin Portal - SvelteKit
```

Responsibilities:

* Customer management
* Fleet management
* Vehicle management
* Device management
* Subscription management
* Firmware management
* User and role management
* Audit logs
* System dashboards

---

### 3.9 Customer API / BFF

Language: Go

Used by:

```text
Customer Portal - SvelteKit
```

Responsibilities:

* Customer fleet dashboard
* Live tracking APIs
* Vehicle details
* Route history
* Alerts
* Notification settings
* Video operations
* Driver management
* Peripheral configuration

---

### 3.10 Mobile API / BFF

Language: Go

Used by:

```text
Flutter Mobile App
```

Responsibilities:

* Lightweight fleet overview
* Vehicle search
* Live location
* Push notification registration
* Alert feed
* Live stream request
* Video playback request
* Mobile-optimized payloads

---

## 4. Database-First Gateway Design

The Device Gateway owns the gateway database.

Recommended gateway tables:

```text
device_connection_session
device_raw_message
device_position_event
device_alarm_event
device_ai_event
device_status_event
device_video_event
device_command
device_command_response
device_latest_state
```

### 4.1 device_raw_message

Stores every incoming device packet.

Fields:

```text
id
tenant_id
device_id
protocol
message_type
message_sequence
raw_payload
parsed_payload
received_at
source_ip
processing_status
created_at
```

### 4.2 device_position_event

Stores GPS/location events.

Fields:

```text
id
tenant_id
device_id
vehicle_id
latitude
longitude
speed
heading
altitude
gps_time
satellite_count
gps_fix_status
ignition_status
raw_message_id
received_at
created_at
```

### 4.3 device_alarm_event

Stores device-generated alarms.

Fields:

```text
id
tenant_id
device_id
vehicle_id
alarm_type
alarm_code
severity
latitude
longitude
speed
event_time
raw_payload
raw_message_id
received_at
created_at
```

Alarm types include:

```text
overspeed
sos
fatigue_driving
distracted_driving
smoking
phone_call
seatbelt
forward_collision
pedestrian_collision
lane_departure
virtual_bumper
front_vehicle_start
harsh_event
device_power_event
```

### 4.4 device_status_event

Stores device health and connectivity events.

Fields:

```text
id
tenant_id
device_id
vehicle_id
network_type
network_status
gps_status
recording_status
storage_status
storage_capacity
storage_available
firmware_version
battery_or_power_status
ignition_status
received_at
created_at
```

### 4.5 device_video_event

Stores video-related events.

Fields:

```text
id
tenant_id
device_id
vehicle_id
event_type
camera_channel
stream_session_id
recording_start_time
recording_end_time
storage_location
download_status
raw_message_id
received_at
created_at
```

### 4.6 device_command

Stores outbound device commands.

Fields:

```text
id
tenant_id
device_id
vehicle_id
command_type
command_payload
status
requested_by
requested_at
sent_at
expires_at
correlation_id
created_at
updated_at
```

Command types:

```text
start_live_stream
stop_live_stream
request_playback
download_video
take_photo
remote_config
firmware_upgrade
reboot_device
set_parameters
```

### 4.7 device_command_response

Stores responses from devices.

Fields:

```text
id
tenant_id
device_id
command_id
response_status
response_payload
received_at
created_at
```

---

## 5. CDC and NATS JetStream Design

Debezium captures inserts/updates from gateway tables and publishes to NATS JetStream.

Recommended subjects:

```text
telemetry.raw.created
telemetry.position.created
telemetry.alarm.created
telemetry.ai_event.created
telemetry.status.created
telemetry.video.created
device.command.created
device.command.response.created
```

Consumers should be idempotent.

Every event should include:

```text
event_id
event_type
tenant_id
device_id
vehicle_id
source_table
source_record_id
occurred_at
published_at
schema_version
payload
```

---

## 6. Admin Portal Implementation Scope

Framework:

```text
SvelteKit
```

Pages to implement:

```text
/dashboard
/customers
/fleets
/vehicles
/devices
/subscriptions
/firmware
/alerts
/users
/audit-logs
/settings
```

### 6.1 Admin Dashboard Page

Features:

* KPI cards
* Total customers
* Active fleets
* Connected vehicles
* Online devices
* Active streams
* Critical alerts
* Telemetry ingestion chart
* Subscription distribution chart
* Device health widget
* Recent alerts table
* Latest onboarded customers
* Quick actions

### 6.2 Customers Page

Features:

* Customer search
* Customer filters
* Customer table
* Customer details drawer
* Add customer
* Suspend customer
* Edit subscription
* Impersonate customer
* Export customers

### 6.3 Devices Page

Features:

* Device KPIs
* Search and filters
* Device table
* Selected device side panel
* Device live status
* Assigned vehicle preview
* Recent device activity
* Quick actions

Device table columns:

```text
Device
Model
Customer
Fleet
Assigned Vehicle
Connectivity
GPS
Recording
Firmware
Last Seen
Status
Actions
```

Device quick actions:

```text
View Details
Remote Config
Start Live Stream
Reboot Device
Trigger Firmware Update
```

### 6.4 Device Onboarding Page

Features:

* Multi-step onboarding:

  1. Customer
  2. Fleet
  3. Vehicle
  4. Device
  5. Connectivity
  6. Review

Device fields:

```text
Device ID
IMEI
SIM Number
Firmware Version
Camera Channels
GPS Antenna
Customer
Fleet
Vehicle
Driver
Installation Date
Installed By
Notes
```

Live validation:

```text
4G Network
GPS Satellites
Storage Status
Ignition Status
Device Online
```

### 6.5 Subscription Plans Page

Features:

* Plan cards
* Plan feature matrix
* Pricing management
* Entitlement management
* Active subscriptions widget
* MRR by plan
* Churn widget
* Usage distribution

---

## 7. Customer Portal Implementation Scope

Framework:

```text
SvelteKit
```

Pages:

```text
/dashboard
/map
/vehicles
/vehicles/:id
/live-video
/video-playback
/alerts
/notifications
/drivers
/reports
/settings
```

Features:

* Fleet overview
* Real-time map
* Vehicle details
* Trip history
* Route replay
* Live stream start/stop
* Camera channel selection
* Video playback
* Video download
* Alert configuration
* Notification setup
* Driver management
* Peripheral configuration

---

## 8. Flutter Mobile App Implementation Scope

Pages:

```text
Login
Fleet Overview
Vehicle List
Vehicle Details
Live Map
Alert Feed
Live Video
Video Playback
Notifications
Settings
```

Mobile features:

* Push notifications
* Live location tracking
* Vehicle status
* Alert feed
* SOS and critical alert visibility
* Start live stream
* View playback clips
* Driver/vehicle search

---

## 9. Initial Codex Implementation Tasks

### Task 1: Create Repository Structure

Create a monorepo:

```text
vehicle-telemetry-platform/
  apps/
    admin-portal/
    customer-portal/
    mobile-app/
  services/
    admin-api/
    customer-api/
    mobile-api/
    device-gateway/
    tracking-service/
    alert-service/
    video-service/
    device-health-service/
    subscription-service/
    notification-service/
  packages/
    shared-proto/
    shared-config/
    shared-ui/
  infrastructure/
    docker/
    k8s/
    debezium/
    nats/
    postgres/
  docs/
```

---

### Task 2: Implement Go Service Template

For each Go service, use:

```text
cmd/
  api/
    main.go
internal/
  config/
  domain/
  handler/
  service/
  repository/
  events/
  middleware/
migrations/
Dockerfile
go.mod
```

Include:

* Health endpoint: `GET /health`
* Readiness endpoint: `GET /ready`
* Config from environment variables
* Structured logging
* PostgreSQL connection
* NATS connection where required

---

### Task 3: Implement Gateway Database Migrations

Create PostgreSQL migrations for:

```text
tenants
customers
fleets
vehicles
devices
device_connection_session
device_raw_message
device_position_event
device_alarm_event
device_ai_event
device_status_event
device_video_event
device_command
device_command_response
device_latest_state
```

Include indexes for:

```text
tenant_id
device_id
vehicle_id
received_at
created_at
message_type
alarm_type
status
```

---

### Task 4: Implement Device Gateway Skeleton

Create Go Device Gateway with:

* TCP listener placeholder
* HTTP ingest endpoint for testing
* Raw payload persistence
* Message type routing
* Normalized event persistence
* Device session tracking
* Command polling/dispatch skeleton

Testing endpoint:

```http
POST /ingest/test
```

Example payload:

```json
{
  "tenant_id": "tenant_001",
  "device_id": "MC105-3B8F-9A21",
  "message_type": "position",
  "payload": {
    "latitude": -6.7924,
    "longitude": 39.2083,
    "speed": 64,
    "heading": 120,
    "satellite_count": 8,
    "gps_fix_status": "fix",
    "ignition_status": "on",
    "event_time": "2025-05-18T10:24:00Z"
  }
}
```

---

### Task 5: Configure Debezium

Create Debezium connector config for PostgreSQL gateway database.

Capture tables:

```text
device_raw_message
device_position_event
device_alarm_event
device_ai_event
device_status_event
device_video_event
device_command
device_command_response
```

Output should be routed to NATS JetStream subjects by event type.

---

### Task 6: Configure NATS JetStream

Create streams:

```text
TELEMETRY
DEVICE_COMMANDS
ALERTS
VIDEO
NOTIFICATIONS
```

Suggested subjects:

```text
telemetry.>
device.command.>
alert.>
video.>
notification.>
```

Use durable consumers for each processing service.

---

### Task 7: Implement Tracking Service Consumer

Consume:

```text
telemetry.position.created
```

Implement:

* Idempotency check
* Latest vehicle location update
* Route history insert
* Trip detection placeholder

Expose APIs:

```http
GET /vehicles/:id/location
GET /vehicles/:id/route-history
GET /vehicles/:id/trips
```

---

### Task 8: Implement Alert Service Consumer

Consume:

```text
telemetry.position.created
telemetry.alarm.created
telemetry.status.created
```

Implement:

* Overspeed alert rule
* Ignition alert rule
* SOS alert rule
* AI alarm persistence
* Alert lifecycle table

Expose APIs:

```http
GET /alerts
GET /alerts/:id
POST /alerts/:id/acknowledge
```

---

### Task 9: Implement Video Service Skeleton

Implement APIs:

```http
POST /vehicles/:id/live-stream/start
POST /vehicles/:id/live-stream/stop
GET /vehicles/:id/video/playback
POST /vehicles/:id/video/download
```

Each command writes to `device_command`.

Do not directly call the device from Video Service.

---

### Task 10: Implement Admin Portal Devices Page

Implement SvelteKit page:

```text
/apps/admin-portal/src/routes/devices/+page.svelte
```

Features:

* KPI cards
* Search/filter toolbar
* Devices table
* Selected device details drawer
* Live status cards
* Recent activity list
* Quick actions

Use mock API data first, then connect to Admin API.

---

### Task 11: Implement Admin Portal Customers Page

Implement SvelteKit page:

```text
/apps/admin-portal/src/routes/customers/+page.svelte
```

Features:

* Customer KPIs
* Search/filter toolbar
* Customer table
* Selected customer details drawer
* Add customer button
* Subscription summary
* Quick actions

---

### Task 12: Implement Subscription Plans Page

Implement SvelteKit page:

```text
/apps/admin-portal/src/routes/subscriptions/+page.svelte
```

Features:

* Plan cards
* Feature matrix
* Entitlements
* Active subscriptions widget
* MRR widget
* Usage distribution widget

---

## 10. Coding Rules

* All backend services must be tenant-aware.
* Never query or modify data without tenant context.
* Processing services must be idempotent.
* Gateway must store raw payloads before processing.
* Gateway must acknowledge device messages quickly.
* Customer-facing APIs must not read directly from gateway raw tables.
* Use read models for portal and mobile views.
* Use structured logs with correlation IDs.
* Use database migrations for all schema changes.
* Use environment-based configuration.
* All APIs must expose health and readiness endpoints.
* All commands to devices must be persisted before dispatch.
* All command responses must be stored.

---

## 11. Immediate MVP Deliverables

The MVP should deliver:

1. Admin Portal shell
2. Customers page
3. Devices page
4. Device onboarding page
5. Subscription plans page
6. Go Admin API skeleton
7. Go Device Gateway skeleton
8. PostgreSQL gateway schema
9. Debezium connector config
10. NATS JetStream config
11. Tracking service consumer
12. Alert service consumer
13. Video command skeleton
14. Tenant-aware RBAC foundation

---

## 12. Definition of Done

A feature is considered complete when:

* It has database migrations where needed
* It has API handlers where needed
* It enforces tenant isolation
* It has basic validation
* It has structured logs
* It has error handling
* It has unit tests for business logic
* It has integration tests where applicable
* It is visible in the relevant frontend screen
* It is documented in the service README
