// Throwaway: proves Jenkins can gate a GitHub merge queue.
pipeline {
    agent { label 'yocto' }
    options { timestamps(); timeout(time: 20, unit: 'MINUTES') }
    stages {
        stage('pull request') {
            when { not { branch 'gh-readonly-queue/*/*' } }
            steps { echo 'the real test runs in the merge queue' }
        }
        stage('merge queue') {
            when { branch 'gh-readonly-queue/*/*' }
            steps {
                sh '''
                    git log -3 --oneline
                    cat cases/*
                    sleep "$(cat seconds)"
                    ! grep -rqx fail cases
                '''
            }
        }
    }
}
