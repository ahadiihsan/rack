# Contributing to Inventory Sentinel

Thank you for your interest in contributing to Inventory Sentinel! We welcome contributions from the community to help make this library better.

## Getting Started

1.  **Fork the repository** on GitHub.
2.  **Clone the project** to your local machine.
3.  **Install dependencies**: `go mod download`
4.  **Run tests**: Ensure you have Docker installed (required for integration tests).
    ```bash
    go test -v -race ./...
    ```

## Development Workflow

1.  **Create a branch** for your feature or bug fix: `git checkout -b feature/my-new-feature`.
2.  **Write code and tests**. Ensure all new code is covered by tests.
3.  **Run linting**: `go vet ./...`
4.  **Commit your changes** following the Conventional Commits specification:
    *   `feat: add new reservation strategy`
    *   `fix: handle redis disconnection gracefully`
    *   `docs: update readme examples`
5.  **Push to your branch**: `git push origin feature/my-new-feature`.
6.  **Open a Pull Request**.

## Guidelines

*   **Code Style**: Follow standard Go idioms (Effective Go).
*   **Performance**: This is a high-performance library. Avoid unnecessary allocations in hot paths (`Reserve`, `Commit`).
*   **Backward Compatibility**: Avoid breaking changes to the public `Sentinel` interface if possible.

## License

By contributing, you agree that your contributions will be licensed under its MIT License.
