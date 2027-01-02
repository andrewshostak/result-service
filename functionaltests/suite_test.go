//go:build functional

package functionaltests

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"testing"
	"time"

	cloudtasks "cloud.google.com/go/cloudtasks/apiv2"
	"cloud.google.com/go/cloudtasks/apiv2/cloudtaskspb"
	"github.com/andrewshostak/result-service/testutils"
	"github.com/brianvoe/gofakeit/v6"
	"github.com/gin-gonic/gin"
	"github.com/golang-migrate/migrate/v4"
	migratepg "github.com/golang-migrate/migrate/v4/database/postgres"
	_ "github.com/golang-migrate/migrate/v4/source/file"
	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/suite"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
	"github.com/testcontainers/testcontainers-go/network"
	"github.com/testcontainers/testcontainers-go/wait"
	"google.golang.org/api/option"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
)

const subscriptionEncryptionKey = "i_am_an_encryption_key"

const postgresAlias = "postgres"

const (
	cloudTasksEmulatorAlias = "cloud-tasks-emulator"
	cloudTasksEmulatorPort  = "8123"
)

// Queues created on the emulator via -initial-queue - purged between tests to stop deterministic
// task names (built from auto-incrementing, RESTART IDENTITY'd DB ids) from colliding across tests.
var cloudTasksQueueNames = []string{
	"projects/test-project/locations/europe-west3/queues/check-result",
	"projects/test-project/locations/europe-west3/queues/notify-subscriber",
}

type FunctionalTestSuite struct {
	suite.Suite

	postgresContainer   *postgres.PostgresContainer
	appContainer        testcontainers.Container
	cloudTasksContainer testcontainers.Container
	smocker             testcontainers.Container
	testNetwork         *testcontainers.DockerNetwork

	db            *sqlx.DB
	cloudTasksAPI *cloudtasks.Client

	apiBaseURL      string
	smockerAdminURL string
	smockerBaseURL  string
	httpClient      *http.Client
}

// called once before all tests
func (s *FunctionalTestSuite) SetupSuite() {
	ctx := context.Background()

	s.setupNetwork(ctx)
	s.setupPostgres(ctx)
	s.setupCloudTasks(ctx)
	s.setupSmocker(ctx)
	s.setupApplication(ctx)
}

// called once after all tests
func (s *FunctionalTestSuite) TearDownSuite() {
	ctx := context.Background()

	// terminate containers in reverse order
	if s.appContainer != nil {
		s.T().Log("Stopping application container...")
		_ = s.appContainer.Terminate(ctx)
	}

	if s.cloudTasksAPI != nil {
		_ = s.cloudTasksAPI.Close()
	}

	if s.db != nil {
		_ = s.db.Close()
	}

	if s.smocker != nil {
		s.T().Log("Stopping smoker container...")
		_ = s.smocker.Terminate(ctx)
	}

	if s.cloudTasksContainer != nil {
		s.T().Log("Stopping cloud tasks container...")
		_ = s.cloudTasksContainer.Terminate(ctx)
	}

	if s.postgresContainer != nil {
		s.T().Log("Stopping PostgreSQL container...")
		_ = s.postgresContainer.Terminate(ctx)
	}

	if s.testNetwork != nil {
		s.T().Log("Removing test network...")
		_ = s.testNetwork.Remove(ctx)
	}
}

// called before each test
func (s *FunctionalTestSuite) SetupTest() {
	s.cleanDatabase()
	s.resetSmocker()
	s.resetCloudTasks()
}

func (s *FunctionalTestSuite) setupNetwork(ctx context.Context) {
	nw, err := network.New(ctx)
	s.Require().NoError(err)
	s.testNetwork = nw
}

func (s *FunctionalTestSuite) setupPostgres(ctx context.Context) {
	s.T().Log("starting postgresql container...")

	pgContainer, err := postgres.Run(ctx,
		"postgres:15.4-alpine",
		postgres.WithDatabase("postgres"),
		postgres.WithUsername("postgres"),
		postgres.WithPassword("postgres"),
		network.WithNetwork([]string{postgresAlias}, s.testNetwork),
		postgres.BasicWaitStrategies(),
	)
	s.Require().NoError(err)
	s.postgresContainer = pgContainer

	// get connection string
	connectionString, err := pgContainer.ConnectionString(ctx, "sslmode=disable")
	s.Require().NoError(err)

	// connect to database
	s.db, err = sqlx.Connect("postgres", connectionString)
	s.Require().NoError(err)

	// run migrations
	err = s.runMigrations()
	s.Require().NoError(err)
}

func (s *FunctionalTestSuite) setupCloudTasks(ctx context.Context) {
	s.T().Log("starting cloud-tasks-emulator container...")

	reqEmulator := testcontainers.ContainerRequest{
		Image:    "ghcr.io/aertje/cloud-tasks-emulator:2.0.1",
		Networks: []string{s.testNetwork.Name},
		NetworkAliases: map[string][]string{
			s.testNetwork.Name: {cloudTasksEmulatorAlias},
		},
		ExposedPorts: []string{cloudTasksEmulatorPort + "/tcp"},
		Cmd: []string{
			"-host", "0.0.0.0", "-port", cloudTasksEmulatorPort,
			"-initial-queue", cloudTasksQueueNames[0],
			"-initial-queue", cloudTasksQueueNames[1],
			// Lets PurgeQueue (called from resetCloudTasks) also forget previously-used task names,
			// not just pending tasks - that's what frees up deterministic names for reuse across tests.
			"-hard-reset-on-purge-queue",
		},
		WaitingFor: wait.ForListeningPort(cloudTasksEmulatorPort + "/tcp"),
	}

	container, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: reqEmulator,
		Started:          true,
	})
	s.Require().NoError(err)

	s.cloudTasksContainer = container

	emulatorHost, err := container.Host(ctx)
	s.Require().NoError(err)
	emulatorPort, err := container.MappedPort(ctx, cloudTasksEmulatorPort)
	s.Require().NoError(err)

	s.cloudTasksAPI, err = cloudtasks.NewClient(ctx,
		option.WithEndpoint(fmt.Sprintf("%s:%s", emulatorHost, emulatorPort.Port())),
		option.WithoutAuthentication(),
		option.WithGRPCDialOption(grpc.WithTransportCredentials(insecure.NewCredentials())),
	)
	s.Require().NoError(err)
}

func (s *FunctionalTestSuite) setupSmocker(ctx context.Context) {
	s.T().Log("starting smoker container...")

	const smockerAlias = "smocker"
	const smockerPort, smockerAdminPort = "8080", "8081"
	smockerReq := testcontainers.ContainerRequest{
		Image:    "thiht/smocker:0.18.5",
		Networks: []string{s.testNetwork.Name},
		NetworkAliases: map[string][]string{
			s.testNetwork.Name: {smockerAlias},
		},
		ExposedPorts: []string{fmt.Sprintf("%s/tcp", smockerPort), fmt.Sprintf("%s/tcp", smockerAdminPort)},
		WaitingFor:   wait.ForHTTP("/sessions").WithPort("8081/tcp"),
		// TODO: apply verbose output depending on a flag presence
		//LogConsumerCfg: &testcontainers.LogConsumerConfig{
		//	Consumers: []testcontainers.LogConsumer{&TestLogConsumer{prefix: "SMOCKER"}},
		//},
		//Env: map[string]string{
		//	"SMOCKER_LOG_LEVEL": "debug",
		//},
	}

	smockerContainer, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: smockerReq,
		Started:          true,
	})
	s.Require().NoError(err)

	s.smocker = smockerContainer

	adminHost, err := smockerContainer.Host(ctx)
	s.Require().NoError(err)
	adminPort, err := smockerContainer.MappedPort(ctx, smockerAdminPort)
	s.Require().NoError(err)
	s.smockerAdminURL = fmt.Sprintf("http://%s:%s", adminHost, adminPort.Port())
	s.smockerBaseURL = fmt.Sprintf("http://%s:%s", smockerAlias, smockerPort)
}

func (s *FunctionalTestSuite) setupApplication(ctx context.Context) {
	s.T().Log("Starting application container...")

	req := testcontainers.ContainerRequest{
		FromDockerfile: testcontainers.FromDockerfile{
			Context:       "../",
			Dockerfile:    "functionaltests/functional.Dockerfile",
			PrintBuildLog: true,
		},
		Networks:     []string{s.testNetwork.Name},
		ExposedPorts: []string{"8080/tcp"},
		Env: map[string]string{
			"GIN_MODE": gin.TestMode,

			"PG_HOST":     postgresAlias,
			"PG_PORT":     "5432",
			"PG_PASSWORD": "postgres",

			"SECRET_KEY":                         "i_am_a_secret_key",
			"SUBSCRIPTION_ENCRYPTION_KEY":        subscriptionEncryptionKey,
			"HASHED_API_KEYS":                    "a87a39c7ddb9682faa412e209834b92d96470cc21878f391c719b3357a8126387b3817628dca009b5e5a66a9e576bbf9361d8b60a7f85f5cfd3f17c15cfed6b5",
			"FOTMOB_API_BASE_URL":                s.smockerBaseURL,
			"GOOGLE_CLOUD_PROJECT_ID":            "test-project",
			"GOOGLE_CLOUD_REGION":                "europe-west3",
			"GOOGLE_CLOUD_TARGET_URL":            "http://localhost:8080",
			"GOOGLE_CLOUD_SERVICE_ACCOUNT_EMAIL": "test-sa@test-project.iam.gserviceaccount.com",
			"GOOGLE_CLOUD_TASKS_URL":             cloudTasksEmulatorAlias + ":" + cloudTasksEmulatorPort,
			// better to have an absolute path. if it doesn't work - try google-test-credentials.json
			"GOOGLE_APPLICATION_CREDENTIALS": "/app/google-test-credentials.json",
		},
		Cmd: []string{"./bin/server"},
		WaitingFor: wait.ForListeningPort("8080/tcp").
			WithStartupTimeout(20 * time.Second),
		// TODO: apply verbose output depending on a flag presence
		//LogConsumerCfg: &testcontainers.LogConsumerConfig{
		//	Consumers: []testcontainers.LogConsumer{&TestLogConsumer{prefix: "APP"}},
		//},
	}

	appContainer, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: req,
		Started:          true,
	})
	s.Require().NoError(err)
	s.appContainer = appContainer

	// get app URL
	host, err := appContainer.Host(ctx)
	s.Require().NoError(err)
	port, err := appContainer.MappedPort(ctx, "8080")
	s.Require().NoError(err)

	s.apiBaseURL = fmt.Sprintf("http://%s:%s", host, port.Port())
	s.T().Logf("Application running at %s", s.apiBaseURL)

	s.httpClient = &http.Client{
		Timeout: 10 * time.Second,
	}
}

func (s *FunctionalTestSuite) runMigrations() error {
	driver, err := migratepg.WithInstance(s.db.DB, &migratepg.Config{})
	if err != nil {
		return err
	}

	m, err := migrate.NewWithDatabaseInstance("file://../database/migrations", "postgres", driver)
	if err != nil {
		return err
	}

	if err := m.Up(); err != nil && !errors.Is(err, migrate.ErrNoChange) {
		return err
	}

	return nil
}

func (s *FunctionalTestSuite) cleanDatabase() {
	tables := []string{
		"teams",
		"provider_teams",
		"matches",
		"aliases",
		"subscriptions",
		"provider_matches",
		"check_result_tasks",
	}
	for _, table := range tables {
		_, err := s.db.Exec(fmt.Sprintf("TRUNCATE TABLE %s RESTART IDENTITY CASCADE", table))
		s.Require().NoError(err, "Failed to truncate table: "+table)
	}
}

// mockFotmobSignatureIngredients is called in every test that triggers a real fotmob call since resetSmocker wipes mocks each time, but the app container is shared across the whole suite, so in practice only the first such test actually hits these mocks.
func (s *FunctionalTestSuite) mockFotmobSignatureIngredients() {
	const scriptPath = "/_next/static/chunks/pages/_app-test.js"

	testutils.MockHTTPRequest(s.T(), s.smockerAdminURL, "/",
		testutils.WithResponseBody(`<script src="`+s.smockerBaseURL+scriptPath+`" defer="" crossorigin="anonymous"></script>`),
	)

	testutils.MockHTTPRequest(s.T(), s.smockerAdminURL, scriptPath,
		testutils.WithResponseBody(testutils.FakeAppScript(gofakeit.Regex("[0-9]{13}"), "production:"+gofakeit.Regex("[0-9a-f]{40}"), gofakeit.Regex("[0-9a-f]{64}"))),
	)
}

func (s *FunctionalTestSuite) resetSmocker() {
	resp, err := http.Post(s.smockerAdminURL+"/reset", "application/json", nil)
	s.Require().NoError(err)
	defer resp.Body.Close()

	s.Require().Equal(http.StatusOK, resp.StatusCode, "failed to reset smocker")
}

func (s *FunctionalTestSuite) resetCloudTasks() {
	ctx := context.Background()

	for _, queueName := range cloudTasksQueueNames {
		_, err := s.cloudTasksAPI.PurgeQueue(ctx, &cloudtaskspb.PurgeQueueRequest{Name: queueName})
		s.Require().NoError(err, "failed to purge queue: "+queueName)
	}
}

func (s *FunctionalTestSuite) DB() *sqlx.DB {
	return s.db
}

func (s *FunctionalTestSuite) APIBaseURL() string {
	return s.apiBaseURL
}

func TestServerSuite(t *testing.T) {
	suite.Run(t, new(FunctionalTestSuite))
}

type TestLogConsumer struct {
	prefix string
}

// Accept is called for each new log row
func (g *TestLogConsumer) Accept(l testcontainers.Log) {
	// adding prefix for readability
	fmt.Printf("[%s] %s", g.prefix, string(l.Content))
}
