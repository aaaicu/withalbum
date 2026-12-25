An empty folder on purpose. compose.yaml mounts it where a backup disk
would be when none is set in .env (docs/DOCKER.md, "백업"), so the server
container can reach no external disk by default.
