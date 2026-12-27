## [1.4.0](https://github.com/cactus-platform/saguaro/compare/cli%2Fv1.3.0...cli%2Fv1.4.0) (2026-12-27)

### Features

* **cli:** cactus domain, and the addresses of an environment ([9898911](https://github.com/cactus-platform/saguaro/commit/9898911a5ecdec99f95308226a15c27dd5b4d131))
* **cli:** cactus runs, and schedules, queues and retries in function show ([682107c](https://github.com/cactus-platform/saguaro/commit/682107c7d8d5d458f60663dba9466ce9d4db18fb))
* **cli:** sends only changed files, tells which functions changed, and accepts Class::method ([43ff964](https://github.com/cactus-platform/saguaro/commit/43ff964a215333e415b2e30b08bc6c3ac3ce0145))
* **cli:** steps of a workflow in runs show and function show, and runs send ([8de3596](https://github.com/cactus-platform/saguaro/commit/8de35966d816d878293797fd507e7ca784587f0d))
* **sdk:** lists, starts, cancels and restarts runs ([2653fca](https://github.com/cactus-platform/saguaro/commit/2653fca5a390df1d4a22c2b35fa7da600a925d80))
* **sdk:** manages the domains of a project, and tells where an environment answers ([5da946c](https://github.com/cactus-platform/saguaro/commit/5da946c726b32ae1475545cdd29cb53a61591d92))
* **sdk:** uploads only the files that changed, and rebuilds on request ([af3b72e](https://github.com/cactus-platform/saguaro/commit/af3b72ec49379be3cf25a36de59c9fb5c9f25c3a))

## [1.3.0](https://github.com/cactus-platform/saguaro/compare/cli%2Fv1.2.0...cli%2Fv1.3.0) (2026-12-27)

### Features

* **cli:** adds cactus ui, a terminal interface over the whole platform ([e3b5aa8](https://github.com/cactus-platform/saguaro/commit/e3b5aa8be7c74b37c230bd15614a18c7401c99d3))
* **cli:** calls a function by its name with invoke --by-name ([420d61d](https://github.com/cactus-platform/saguaro/commit/420d61ddd04bd944a18d768f5341f686e782d2dd))
* **cli:** imports and compares variables, and completes names with Tab ([c845884](https://github.com/cactus-platform/saguaro/commit/c845884c71b4da244e316e70a63b398d3388159f))
* **cli:** lays out what a call of a function goes through ([64b873e](https://github.com/cactus-platform/saguaro/commit/64b873e161bf143fee1fc198d653413ac1975719))
* **cli:** lists, rolls back and promotes deployments, and shows functions and the stack ([3a73018](https://github.com/cactus-platform/saguaro/commit/3a7301808cc6b09d3cfd327ab6ec5e3250e1bce5))
* **cli:** manages environments with cactus environment ([c88e9bf](https://github.com/cactus-platform/saguaro/commit/c88e9bf1db9139ead15e66e2e5b3093442d829c4))
* **cli:** remembers a project with cactus project use, and takes names in --project ([4bd01dd](https://github.com/cactus-platform/saguaro/commit/4bd01dd33185c653ffa67b20193440a9e061bd45))
* **cli:** remembers where the terminal interface was left ([9f6873f](https://github.com/cactus-platform/saguaro/commit/9f6873f20b5edd997a91488779cf33db519e7a38))
* **cli:** shows progress while it uploads, builds, reads and fetches ([bce959a](https://github.com/cactus-platform/saguaro/commit/bce959ac288ae5478b1e565feb56f9d229d838e1))
* **cli:** shows the Git state of the directory in status and overview, and warns in deploy ([611892c](https://github.com/cactus-platform/saguaro/commit/611892c2e1cdc44d58f7651fb87d85f92043edef))
* **cli:** shows the platform or a project on one page with cactus overview ([c2d1b8d](https://github.com/cactus-platform/saguaro/commit/c2d1b8dba284198de6a88b69e7762e858d190eb4))
* **sdk:** calls a function by its name ([88f368c](https://github.com/cactus-platform/saguaro/commit/88f368ceaf1bbf70a6b8407c4b5f875ff2a9e972))
* **sdk:** deploys to an environment, and reads deployments, the stack, functions and the map ([cde5388](https://github.com/cactus-platform/saguaro/commit/cde5388c88250c25edcb138d4ce2f700f7eff014))
* **sdk:** lists functions with their settings on request ([d6a3e0a](https://github.com/cactus-platform/saguaro/commit/d6a3e0ace50d3cc5212e78789d9475f742490bea))
* **sdk:** reads one environment, and the Git binding of a project ([72ae801](https://github.com/cactus-platform/saguaro/commit/72ae801f085f5a6a2690b51eede90f8ae17525fd))
* **sdk:** tells the progress of an upload ([bd9dc27](https://github.com/cactus-platform/saguaro/commit/bd9dc272d018a3657356009cb5d952400199764e))

### Bug Fixes

* **cli:** opens the X-ray of a call from its reply, and refuses to roll back to what is served ([ff1cd86](https://github.com/cactus-platform/saguaro/commit/ff1cd86332f462e1fa90c73cce248ae378ef722e))

## [1.2.0](https://github.com/cactus-platform/saguaro/compare/cli%2Fv1.1.0...cli%2Fv1.2.0) (2026-12-26)

### Features

* **cli:** names the secrets that deploy leaves out, and adds --dry-run ([34c4106](https://github.com/cactus-platform/saguaro/commit/34c41068988e90b463e542bfb484dcd56e226ce9))

### Bug Fixes

* **sdk:** leaves .env files out of uploads, and what .cactusignore names ([b28c253](https://github.com/cactus-platform/saguaro/commit/b28c253a40710dbe0a6a25e653677da11e59116d))

## [1.1.0](https://github.com/cactus-platform/saguaro/compare/cli%2Fv1.0.0...cli%2Fv1.1.0) (2026-12-26)

### Features

* **cli:** shows the versions of all parts, and the commands of Graft ([96ccbbd](https://github.com/cactus-platform/saguaro/commit/96ccbbd54153bfa0afc5459cd24cfd5b1287e498))
* **sdk:** adds the profiles, shared by the tools of Cactus ([cedbbad](https://github.com/cactus-platform/saguaro/commit/cedbbadc9b5364eff6e9421b2dbb052dda70ae5f))
* **sdk:** asks the platform for its version and the CLI it recommends ([8ff8ff0](https://github.com/cactus-platform/saguaro/commit/8ff8ff07baa058b42dfb4eee2735f6186a2160e3))

### Bug Fixes

* **cli:** tells a platform that answers something else from one that does not ([3075d49](https://github.com/cactus-platform/saguaro/commit/3075d494eb115674dc5157517ecad66db58fe97f))

## 1.0.0 (2026-12-26)

### Features

* **cli:** adds the cactus command line ([2bb76dd](https://github.com/cactus-platform/saguaro/commit/2bb76dd963424002a29a20f9fa3a4f620ef96c11))
* **sdk:** adds the Go SDK of the Cactus API ([ca7d3b6](https://github.com/cactus-platform/saguaro/commit/ca7d3b654f645e6ec44821699a6cbc176e3e660e))
