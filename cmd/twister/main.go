package main

import (
	"crypto/rand"
	"errors"
	"fmt"
	"log"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/wewantthefunk/twister-aws"
	"github.com/wewantthefunk/twister-aws/internal/awsserver"
	"github.com/wewantthefunk/twister-aws/internal/config"
	"github.com/wewantthefunk/twister-aws/internal/console"
	"github.com/wewantthefunk/twister-aws/internal/credentials"
	"github.com/wewantthefunk/twister-aws/internal/ec2"
	"github.com/wewantthefunk/twister-aws/internal/iam"
	"github.com/wewantthefunk/twister-aws/internal/lambda"
	"github.com/wewantthefunk/twister-aws/internal/paramstore"
	"github.com/wewantthefunk/twister-aws/internal/readme"
	"github.com/wewantthefunk/twister-aws/internal/s3buckets"
	"github.com/wewantthefunk/twister-aws/internal/secretsmanager"
	"github.com/wewantthefunk/twister-aws/internal/secretstore"
	"github.com/wewantthefunk/twister-aws/internal/sqs"
	"github.com/wewantthefunk/twister-aws/internal/ssm"
	"github.com/wewantthefunk/twister-aws/internal/sts"
)

// sqsSink implements s3buckets.S3EventSink for S3 → SQS notifications.
type sqsSink struct{ m *sqs.Manager }

func (a *sqsSink) EnqueueS3Event(sqsRegion, queueName, eventJSON string) error {
	_, _, err := a.m.SendMessage(sqsRegion, queueName, eventJSON)
	return err
}

// getenvFirst returns the first non-empty environment variable among keys, or fallback.
func getenvFirst(keys []string, fallback string) string {
	for _, k := range keys {
		if v := os.Getenv(k); v != "" {
			return v
		}
	}
	return fallback
}

func main() {
	cfgPath := getenvFirst([]string{"TWISTER_SERVER_CONFIG", "SECRETS_LOCAL_SERVER_CONFIG"}, "server.json")
	cfg, err := config.Load(cfgPath)
	if err != nil {
		log.Fatalf("load server config %s: %v", cfgPath, err)
	}

	dataPath := getenvFirst([]string{"TWISTER_DATA_PATH", "SECRETS_LOCAL_DATA_PATH"}, cfg.DataPath)
	if s := strings.TrimSpace(dataPath); s != "" {
		if err := os.MkdirAll(filepath.Clean(s), 0o750); err != nil {
			log.Fatalf("dataPath %q: %v", s, err)
		}
	}

	s3Root := getenvFirst([]string{"TWISTER_S3_DATA_PATH"}, config.ResolveWithDataPath(dataPath, cfg.S3DataPath))
	if err := os.MkdirAll(filepath.Clean(s3Root), 0o750); err != nil {
		log.Fatalf("s3 data root %q: %v", s3Root, err)
	}
	s3mgr := s3buckets.NewManager(s3Root)

	sqsRoot := getenvFirst([]string{"TWISTER_SQS_DATA_PATH"}, config.ResolveWithDataPath(dataPath, cfg.SQSDataPath))
	if err := os.MkdirAll(filepath.Clean(sqsRoot), 0o750); err != nil {
		log.Fatalf("sqs data root %q: %v", sqsRoot, err)
	}
	sqsSvc := sqs.NewService(sqsRoot)
	s3mgr.Events = &sqsSink{m: sqsSvc.Manager}

	lambdaRoot := getenvFirst([]string{"TWISTER_LAMBDA_DATA_PATH"}, config.ResolveWithDataPath(dataPath, cfg.LambdaDataPath))
	if err := os.MkdirAll(filepath.Clean(lambdaRoot), 0o750); err != nil {
		log.Fatalf("lambda data root %q: %v", lambdaRoot, err)
	}
	lambdaSvc := lambda.NewService(lambdaRoot)
	sqsSvc.Manager.DequeueHook = lambdaSvc.OnSQSMessages

	ec2Root := getenvFirst([]string{"TWISTER_EC2_DATA_PATH"}, config.ResolveWithDataPath(dataPath, cfg.EC2DataPath))
	if err := os.MkdirAll(filepath.Clean(ec2Root), 0o750); err != nil {
		log.Fatalf("ec2 data root %q: %v", ec2Root, err)
	}
	ec2Catalog := getenvFirst([]string{"TWISTER_EC2_AMI_CATALOG"}, config.ResolveWithDataPath(dataPath, cfg.EC2AmiCatalog))
	ec2Public := strings.TrimSpace(os.Getenv("TWISTER_EC2_PUBLIC_HOST"))

	ec2AddHost := strings.TrimSpace(getenvFirst([]string{"TWISTER_EC2_DOCKER_ADD_HOST"}, cfg.EC2DockerAddHost))
	if strings.EqualFold(ec2AddHost, "none") {
		ec2AddHost = "none"
	} else if ec2AddHost == "" {
		ec2AddHost = "host.docker.internal:host-gateway"
	}

	ec2ContainerEP := strings.TrimSpace(getenvFirst([]string{"TWISTER_EC2_CONTAINER_ENDPOINT_URL"}, cfg.EC2ContainerTwisterEndpoint))
	if strings.EqualFold(ec2ContainerEP, "none") {
		ec2ContainerEP = "none"
	} else if ec2ContainerEP == "" {
		ec2ContainerEP = "http://host.docker.internal:" + config.ListenPort(cfg.ListenAddress)
	}

	var ec2ExtraEnv map[string]string
	if cfg.EC2ContainerExtraEnv != nil {
		ec2ExtraEnv = maps.Clone(cfg.EC2ContainerExtraEnv)
	}

	ec2Svc, err := ec2.NewService(ec2.ServiceConfig{
		DataRoot:                 ec2Root,
		CatalogPath:              ec2Catalog,
		PublicHost:               ec2Public,
		DockerAddHost:            ec2AddHost,
		ContainerTwisterEndpoint: ec2ContainerEP,
		ContainerExtraEnv:        ec2ExtraEnv,
	})
	if err != nil {
		log.Fatalf("ec2 service: %v", err)
	}

	data := secretstore.NewStore()

	secretsCSVPath := getenvFirst([]string{"TWISTER_SECRETS_CSV", "SECRETS_LOCAL_SECRETS_CSV"}, config.ResolveWithDataPath(dataPath, cfg.SecretsCSV))
	if err := secretstore.LoadSecretsCSV(secretsCSVPath, data); err != nil && !errors.Is(err, os.ErrNotExist) {
		log.Fatalf("load secrets CSV %s: %v", secretsCSVPath, err)
	}

	secretsPath := config.ResolveWithDataPath(dataPath, cfg.SecretsFile)
	if err := secretstore.LoadSecretsJSON(secretsPath, data); err != nil && !errors.Is(err, os.ErrNotExist) {
		log.Fatalf("load %s: %v", secretsPath, err)
	}
	secretstore.SeedDefaults(data)

	pstore := paramstore.NewStore()
	parametersCSVPath := getenvFirst([]string{"TWISTER_PARAMETERS_CSV"}, config.ResolveWithDataPath(dataPath, cfg.ParametersCSV))
	if err := paramstore.LoadParametersCSV(parametersCSVPath, pstore); err != nil && !errors.Is(err, os.ErrNotExist) {
		log.Fatalf("load parameters CSV %s: %v", parametersCSVPath, err)
	}
	parametersPath := getenvFirst([]string{"TWISTER_PARAMETERS_JSON"}, config.ResolveWithDataPath(dataPath, cfg.ParametersFile))
	if err := paramstore.LoadParametersJSON(parametersPath, pstore); err != nil && !errors.Is(err, os.ErrNotExist) {
		log.Fatalf("load %s: %v", parametersPath, err)
	}

	credPath := getenvFirst([]string{"TWISTER_CREDENTIALS_CSV", "SECRETS_LOCAL_CREDENTIALS_CSV"}, config.ResolveWithDataPath(dataPath, cfg.CredentialsFile))
	provider, err := credentials.FromFile(credPath)
	if err != nil {
		log.Fatalf("load credentials CSV %s: %v", credPath, err)
	}
	if provider.IsEmpty() {
		log.Printf("no credentials in %s — run: aws iam create-access-key --endpoint-url http://<host>/ --region <region>  (adds first key to the allowlist and this file)", credPath)
	}

	pid := os.Getpid()
	pidLogPath := getenvFirst([]string{"TWISTER_PID_FILE", "SECRETS_LOCAL_PID_FILE"}, config.ResolveWithDataPath(dataPath, cfg.PIDFile))
	if err := os.WriteFile(pidLogPath, []byte(fmt.Sprintf("%d\n", pid)), 0o644); err != nil {
		log.Fatalf("write pid log file %s: %v", pidLogPath, err)
	}
	fmt.Fprintf(os.Stdout, "Twister pid %d (also written to %s)\n", pid, pidLogPath)

	iamSvc := iam.New(provider)
	router, err := awsserver.NewRouter(provider, iamSvc, secretsmanager.New(data, secretsCSVPath), ssm.New(pstore, parametersCSVPath), lambdaSvc)
	if err != nil {
		log.Fatal(err)
	}
	router.SQS = sqsSvc
	router.EC2 = ec2Svc
	router.STS = sts.New()

	log.Printf("Twister listening on %s (dataPath=%q, s3Root=%q, sqsRoot=%q, lambdaRoot=%q, ec2Root=%q, %d secrets, %d parameters, %d access keys; secrets CSV %s, parameters CSV %s, creds %s)", cfg.ListenAddress, dataPath, s3Root, sqsRoot, lambdaRoot, ec2Root, data.Count(), pstore.Count(), provider.AccessKeyCount(), secretsCSVPath, parametersCSVPath, credPath)

	ref := &awsserver.Refresher{
		Provider:           provider,
		Store:              data,
		SecretsCSVPath:     secretsCSVPath,
		SecretsJSONPath:    secretsPath,
		ParamStore:         pstore,
		ParametersCSVPath:  parametersCSVPath,
		ParametersJSONPath: parametersPath,
		EC2:                ec2Svc,
		IAM:                iamSvc,
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/health", awsserver.Health)
	mux.HandleFunc("/refresh", ref.Refresh)
	mux.HandleFunc("/readme", readme.Plain(twister.ReadmeMarkdown))
	mux.HandleFunc("/readme.html", readme.HTML(twister.ReadmeMarkdown))
	if err := mountConsole(mux, cfg, dataPath, ref, provider, data, secretsCSVPath, pstore, parametersCSVPath, iamSvc, s3mgr, sqsSvc, lambdaSvc, ec2Svc); err != nil {
		log.Fatal(err)
	}
	mux.Handle("/", &awsserver.PrimaryHandler{
		Provider:          provider,
		S3:                s3mgr,
		API:               router,
		Lambda:            lambdaSvc,
		MaxS3PutBodyBytes: cfg.S3MaxPutBodyBytes,
	})

	srv := &http.Server{
		Addr:              cfg.ListenAddress,
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
	}
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}

func consoleDisabled(cfg config.Server) bool {
	if cfg.ConsoleDisabled {
		return true
	}
	v := strings.ToLower(strings.TrimSpace(os.Getenv("TWISTER_CONSOLE")))
	return v == "0" || v == "off" || v == "false" || v == "disabled"
}

const consolePasswordFile = "console.password"

func generateConsolePassword() (string, error) {
	const alphabet = "abcdefghijkmnopqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	b := make([]byte, 20)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	out := make([]byte, len(b))
	for i, v := range b {
		out[i] = alphabet[int(v)%len(alphabet)]
	}
	return string(out), nil
}

// loadOrCreateConsolePassword reuses a persisted generated password when the file
// exists and meets policy; otherwise it creates a new password and writes it.
func loadOrCreateConsolePassword(path string) (password string, created bool, err error) {
	b, err := os.ReadFile(path)
	if err == nil {
		password = strings.TrimSpace(string(b))
		if console.PasswordMeetsPolicy(password) {
			return password, false, nil
		}
		log.Printf("console password file %s is invalid; generating a new password", path)
	} else if !os.IsNotExist(err) {
		return "", false, err
	}
	password, err = generateConsolePassword()
	if err != nil {
		return "", false, err
	}
	if err := writeConsolePasswordFile(path, password); err != nil {
		return "", false, err
	}
	return password, true, nil
}

func writeConsolePasswordFile(path, password string) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "console-password-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	defer func() { _ = os.Remove(tmpPath) }()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.WriteString(password + "\n"); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpPath, path)
}

func mountConsole(
	mux *http.ServeMux,
	cfg config.Server,
	dataPath string,
	ref *awsserver.Refresher,
	provider *credentials.Provider,
	secrets *secretstore.Store,
	secretsCSV string,
	params *paramstore.Store,
	parametersCSV string,
	iamSvc *iam.Service,
	s3mgr *s3buckets.Manager,
	sqsSvc *sqs.Service,
	lambdaSvc *lambda.Service,
	ec2Svc *ec2.Service,
) error {
	if consoleDisabled(cfg) {
		log.Printf("management console disabled")
		return nil
	}
	password := strings.TrimSpace(getenvFirst([]string{"TWISTER_CONSOLE_PASSWORD"}, cfg.ConsolePassword))
	generated := false
	passwordFile := ""
	if password == "" {
		passwordFile = config.ResolveWithDataPath(dataPath, consolePasswordFile)
		var err error
		password, generated, err = loadOrCreateConsolePassword(passwordFile)
		if err != nil {
			return fmt.Errorf("console password: %w", err)
		}
	}
	if !console.PasswordMeetsPolicy(password) {
		return fmt.Errorf("console password must be at least 12 characters (set TWISTER_CONSOLE_PASSWORD)")
	}
	ui := console.New(password, &console.Server{
		Secrets:        secrets,
		SecretsCSV:     secretsCSV,
		Parameters:     params,
		ParametersCSV:  parametersCSV,
		IAM:            iamSvc,
		S3:             s3mgr,
		SQS:            sqsSvc,
		Lambda:         lambdaSvc,
		EC2:            ec2Svc,
		Refresh:        ref,
		AccessKeyCount: provider.AccessKeyCount,
	})
	mux.Handle("/console", ui)
	mux.Handle("/console/", ui)
	port := config.ListenPort(cfg.ListenAddress)
	if generated {
		fmt.Fprintf(os.Stdout, "Twister console: http://127.0.0.1:%s/console/  password: %s\n", port, password)
		fmt.Fprintf(os.Stdout, "Saved generated console password to %s\n", passwordFile)
		fmt.Fprintf(os.Stdout, "Set TWISTER_CONSOLE_PASSWORD to choose a password, or TWISTER_CONSOLE=off to disable the console.\n")
	} else {
		fmt.Fprintf(os.Stdout, "Twister console: http://127.0.0.1:%s/console/\n", port)
		if passwordFile != "" {
			fmt.Fprintf(os.Stdout, "Console password loaded from %s\n", passwordFile)
		}
	}
	return nil
}
