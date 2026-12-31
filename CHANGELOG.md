# Changelog

## v0.5.0 (2026-12-31)

### Features

- **update:** look every 15 minutes, type the interval, keep the icon in the status bar ([df50303](https://github.com/tperraut/calin/commit/df50303583df6e4b8dc9891faa32ef0433da2c0b))

## v0.4.0 (2026-12-31)

### Features

- **app:** offer to remove a task's containers when it is archived ([59ae6a0](https://github.com/tperraut/calin/commit/59ae6a033b94880d3fcde13a6a8c27df11a962c3))
- **server:** list a task's containers and remove the confirmed ones ([3972915](https://github.com/tperraut/calin/commit/397291518720162941488c1cbb4e72f9c0fea824))

### Fixes

- **server:** start no turn of a session while its container is removed ([a128a73](https://github.com/tperraut/calin/commit/a128a73412a0567691a075d2876392ef605effdd))
- **core:** open a session whose root is lost, and say that a note below an archived one stays unread ([625763c](https://github.com/tperraut/calin/commit/625763cdd4c15cf4f17896769518964c1a6be4d2))
- **server:** decide what a clean-up deletes after its containers are gone ([8c1bedf](https://github.com/tperraut/calin/commit/8c1bedfa4ccbb3698a90fb558e7561a4b7cd0db4))
- **core:** no session below an archived one starts an agent or keeps it ([34b3a03](https://github.com/tperraut/calin/commit/34b3a0398515f91dbfbcf44b5e97e4b32357dc6b))
- **app:** say that a --rm container may lose its anonymous volumes ([f4d72ac](https://github.com/tperraut/calin/commit/f4d72aca5dff94bbf9bc2d0f78527bd99234dfa8))
- **core:** archiving a task releases the agents of the sessions below it ([1e5ca3e](https://github.com/tperraut/calin/commit/1e5ca3e1efe5f653871971626cfa98411b01b487))

## v0.3.0 (2026-12-31)

### Features

- **app:** show the disk space Calin uses in the machine's tooltip ([714d80a](https://github.com/tperraut/calin/commit/714d80a5fbf4ec263ae22eb6d990ddcd304067a7))
- **app:** show the disk's space after the memory in the status bar ([39faf4f](https://github.com/tperraut/calin/commit/39faf4f8f5eb32b15da5fe049be640980b30f8f7))
- **github:** list every open item, keep the rows a failed read had, and say how old they are ([157af24](https://github.com/tperraut/calin/commit/157af248c6812ecc3adf9cc7be65bf31c5ad3187))

### Fixes

- **git:** free a build folder even when it holds a git repository ([04bf606](https://github.com/tperraut/calin/commit/04bf6068509a74a3cf5b7990442e939862bf3a63))
- **app:** keep a tooltip that grows inside the window ([c9e35d5](https://github.com/tperraut/calin/commit/c9e35d54476132a16293679b6e1da7e5c1ec2446))
- **github:** keep rows through a restart, an unreadable clone and a list that replaces another ([8c1390b](https://github.com/tperraut/calin/commit/8c1390b6faf5570bae5ff0cd72da8f37a461981b))
- **app:** keep the notes above the phone's GitHub lists off its edge ([b8c85e1](https://github.com/tperraut/calin/commit/b8c85e13a6fa3ac409a82a0446d572c5eee08a00))
- **github:** read the server's null as an absent field, and keep the login a failed read had ([e4903c9](https://github.com/tperraut/calin/commit/e4903c9ca5c5581388f57d5155707b06e967da62))
- **server:** never answer the open pull requests from a cut list of every state ([4740cea](https://github.com/tperraut/calin/commit/4740cea2fa84e71265ffa8c9a32332c973c73110))

## v0.2.1 (2026-12-30)

### Fixes

- **work:** recognise every way gh api writes a merge ([144c27d](https://github.com/tperraut/calin/commit/144c27d104cd781d02c00e5d940a14996c3f9c3e))
- **work:** read a merge again when its background command ends ([0d7ada9](https://github.com/tperraut/calin/commit/0d7ada93c698ddb9102193cfa6387e13791ab2dd))
- **work:** show a pull request as merged as soon as an agent's merge ends ([3729c7f](https://github.com/tperraut/calin/commit/3729c7fb55fc38fd50da352519108ee063c429f8))

## v0.2.0 (2026-12-30)

### Features

- **app:** say while Copilot reviews a pull request, and show its base and head branch ([e56391f](https://github.com/tperraut/calin/commit/e56391f043a512dd8e41d344f8b9ee03b840aa80))

### Fixes

- **app:** ask Copilot by the newest read, and remember every review it already gave ([6dbf32c](https://github.com/tperraut/calin/commit/6dbf32cbe1361d8fd053f4d73b1110d4c94f3941))
- **app:** order the reads that follow a Copilot review, and read the pull request again before asking ([b6c9670](https://github.com/tperraut/calin/commit/b6c967012a44d90b07947e18e6b79a61343b2a80))
- **git:** name the bots asked to review a pull request, read with its review threads ([56dfdb0](https://github.com/tperraut/calin/commit/56dfdb0fc6ded7e06df2d5d1f1e1c5364a04a7e6))

## v0.1.0 (2026-12-30)

First release.
