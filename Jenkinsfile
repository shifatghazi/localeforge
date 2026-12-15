// CI for LocaleForge. The "Localization gate" stage is the piece a firmware
// pipeline would reuse: it blocks a build if any translation would break the UI.
pipeline {
    agent { docker { image 'golang:1.22' } }
    environment { GOFLAGS = '-buildvcs=false' }
    options { timeout(time: 20, unit: 'MINUTES') }

    stages {
        stage('Lint') {
            steps {
                sh 'go mod tidy'
                sh 'test -z "$(gofmt -l .)" || (gofmt -l . && exit 1)'
                sh 'go vet ./...'
            }
        }
        stage('Unit tests') {
            steps {
                sh 'go test -race -coverprofile=coverage.out ./...'
                sh 'go tool cover -func=coverage.out | tail -1'
            }
        }
        stage('Localization gate') {
            steps {
                sh 'go run ./cmd/l10n-check -glossary samples/glossary.json samples/*.ts samples/*.xlf'
            }
        }
        stage('Pseudo-locale smoke test') {
            agent { docker { image 'python:3.12-slim' } }
            steps {
                sh 'python3 tools/pseudolocalize.py samples/vehicle_ui_de.ts --glossary samples/glossary.json -o build/vehicle_ui_qps.ts'
            }
        }
        stage('Build images') {
            when { branch 'main' }
            agent any
            steps {
                sh 'docker build --build-arg CMD=server -t localeforge-api:${GIT_COMMIT} .'
                sh 'docker build --build-arg CMD=worker -t localeforge-worker:${GIT_COMMIT} .'
            }
        }
    }
    post {
        always { archiveArtifacts artifacts: 'coverage.out,build/**', allowEmptyArchive: true }
    }
}
