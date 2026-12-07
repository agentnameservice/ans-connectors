# ANS repository template

[Create a repository from this template](https://github.com/agentnameservice/ans-repo-template/generate) to start an Agent Name Service project with the ANS contribution policies, licenses, and shared GitHub Actions workflows.

## Set up the new repository

1. Replace this README with the project's purpose, the ANS specification version it targets (if applicable), and how to use, test, and release it. The [license](LICENSE) identifies the terms for code and documentation.
2. Declare the repository's Maintainer and Reviewer teams and their Write access in the [organization team configuration](https://github.com/agentnameservice/.github/blob/main/peribolos.yml). Once access is applied, uncomment the ownership rule in [.github/CODEOWNERS](.github/CODEOWNERS), substitute the actual team slugs, and link those teams in [MAINTAINERS.md](MAINTAINERS.md).
3. Enable private vulnerability reporting in the repository's security settings and give the ANS organization management App access to the repository.
4. Run the project's CI and the DCO App on a pull request. Use [Manage repository](https://github.com/agentnameservice/.github/actions/workflows/manage-repository.yml) to inspect and enroll the repository with its observed checks. Follow the [organization management guide](https://github.com/agentnameservice/.github#making-changes) to apply the configuration.

The included workflows call the shared ANS contribution check and inactive pull request workflow. The inactivity workflow starts in dry-run mode. GitHub supplies the organization's default issue forms and pull request template.
