$dirname = Split-Path -Parent $MyInvocation.MyCommand.Path
$dirname = Split-Path -Leaf $dirname

$CORE_TEST_DIR = "./src/..."
$DB_TEST_DIR = "./queries/... ./contrib/..."
$DOCKER_COMPOSE_FILE = "./test-databases.docker-compose.yml"

# Reset test docker containers
docker-compose -f "$DOCKER_COMPOSE_FILE" down

# Databases to test (these translate to Go build tags)
$Databases = @(
    "sqlite",
    "mysql_local",
    "mariadb",
    "mysql",
    "postgres"
)

# Databases defined in docker-compose.yml
$DockerDatabases = @{
    "mysql" = $true   
    "mariadb"  = $true
    "postgres" = $true
}

# Empty test array will be built out
$testsToRun = @(

)

# Flags for the test run
$flags = @{
    verbose = $true
    failslow = $false
    runTests = $true
    resetDatabases = $true
}

# Check script arguments that were passed in
foreach ($arg in $args) {
    switch ($arg) {
        "silent" {
            $flags.verbose = $false
            continue
        }
        "failslow" {
            $flags.failslow = $true
            continue
        }
        "fake" {
            $flags.runTests = $false
            continue
        }
        "down" {
            # If the argument is "down", remove all volumes and exit
            foreach ($db in $DockerDatabases.Keys) {
                docker volume rm "${dirname}_go-django_${db}_data" -f
            }
            exit 0
        }
        "noreset" {
            $flags.resetDatabases = $false
            continue
        }
        default {
            $testsToRun += $arg
        }
    }
}

if ($testsToRun.Count -eq 0) {
    # If no specific tests were provided, run all databases
    $testsToRun = $Databases
}

$upString = ""
foreach ($Database in $testsToRun) {
    # Check if the argument is a valid Docker database type
    # if it is, reset the corresponding Docker volume and start the container
    if ($DockerDatabases.ContainsKey($Database)) {
        docker volume rm "${dirname}_go-django_${Database}_data"
        $upString += " $Database"
    }
}

if ($upString -ne "") {
    # Start the Docker containers for the specified databases
    Write-Host "Starting Docker containers for:$upString"
    Invoke-Expression "docker-compose -f $DOCKER_COMPOSE_FILE up -d$upString"
} else {
    Write-Host "No Docker databases specified, skipping container start."
}

# If the runTests flag is false, skip the test execution
if (-not $flags.runTests) {
    Write-Host "Skipping test execution as per the 'fake' flag."
    exit 0
}

$errors = @(

)

# Run DB-agnostic core tests once globally
$coreCmd = "go test -p=1 -tags=`"testing_auth test`" --timeout=30s"
if ($flags.verbose) {
    $coreCmd += " -v"
}
if ($flags.failslow -ne $true) {
    $coreCmd += " --failfast"
}
$coreCmd += " $CORE_TEST_DIR"

Write-Host "Running core tests (db-agnostic)"
Write-Host "Command: $coreCmd"
Write-Host "----------------------------------------"
Invoke-Expression $coreCmd
if ($LASTEXITCODE -ne 0) {
    $errors += "core"
    Write-Host "Core tests failed"
    Write-Host "----------------------------------------"
} else {
    Write-Host "Core tests passed"
    Write-Host "----------------------------------------"
}

# Run tests for each database type
foreach ($Database in $testsToRun) {

    $cmd = "go test -p=1 -tags=`"testing_auth test $Database`" --timeout=30s"
    if ($flags.verbose) {
        $cmd += " -v"
    }
    if ($flags.failslow -ne $true) {
        $cmd += " --failfast"
    }
    
    $cmd += " $DB_TEST_DIR"

    Write-Host "Running tests for $Database"
    Write-Host "Command: $cmd"
    Write-Host "----------------------------------------"
    Invoke-Expression $cmd
    if ($LASTEXITCODE -ne 0) {
        $errors += $Database
        Write-Host "Tests failed for $Database"
        Write-Host "----------------------------------------"
        # exit $LASTEXITCODE
    } else {
        Write-Host "Tests passed for $Database"
        Write-Host "----------------------------------------"
    }
}

foreach ($db in $errors) {
    Write-Host "Tests failed for $db"
}

if ($errors.Count -ne 0) {
    exit 1
}

if ($resetDatabases) {
    # Check if the argument is a valid Docker database type
    # if it is, reset the corresponding Docker volume and start the container
    docker-compose -f "$DOCKER_COMPOSE_FILE" down
    if ($DockerDatabases.ContainsKey($Database)) {
        docker volume rm "${dirname}_go-django_${Database}_data"
        $upString += " $Database"
    }
}