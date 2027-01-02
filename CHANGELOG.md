# Changelog

## [1.3.0](https://github.com/TaliaMarine/dovecot-mailviewer/compare/v1.2.0...v1.3.0) (2027-01-02)


### Features

* **attachments:** the text of each attachment is kept on its own, searched with attachment:word, and read back through MCP and the API ([52c71ef](https://github.com/TaliaMarine/dovecot-mailviewer/commit/52c71eff57041c43519aded2230cc6d9e25215bf))
* **files:** GET /files/dirs and GET /files ([32553b2](https://github.com/TaliaMarine/dovecot-mailviewer/commit/32553b2b16a25ff39060d42b22cb761ba64e747a))
* **files:** the file browser's directory tree and file listing over the planner ([dfe7283](https://github.com/TaliaMarine/dovecot-mailviewer/commit/dfe72839ad89958cf412ed8743a28802c9591363))
* **httpx:** the PDF preview host may be framed by the app, with a policy of its own ([5697f5b](https://github.com/TaliaMarine/dovecot-mailviewer/commit/5697f5b88ac56674dd86bb0c4fe5330a0257ce88))
* **web:** a small safe Markdown reader and the Help pages built from docs/help ([4e836c6](https://github.com/TaliaMarine/dovecot-mailviewer/commit/4e836c6126c72ed1e344129b7f66a7b0961ab22f))
* **web:** a window that is open keeps the list shortcuts to itself, Try it waits for the address, and a stack spec for Help ([d3d25d4](https://github.com/TaliaMarine/dovecot-mailviewer/commit/d3d25d4803534ef4e61e48973e5b412beed02789))
* **web:** LiveFilePreview, one attachment shown inline, and a Preview button in the reader ([6f4accb](https://github.com/TaliaMarine/dovecot-mailviewer/commit/6f4accb0429cd10540eedd92e06d6676cfa77b11))
* **web:** the Files place: a tree of labels, people, folders, dates or types, the files of a directory, and the open file with its message ([6b90979](https://github.com/TaliaMarine/dovecot-mailviewer/commit/6b90979e8ae0af72765522c5a363d4ef74dd7439))
* **web:** the Help button and ? key, Search help under a refused search, and a Connections link to the AI guide ([591a727](https://github.com/TaliaMarine/dovecot-mailviewer/commit/591a727bae8f9e6c9e91e7294cc6edc3900078f1))
* **web:** the PDF preview host, pdf.js in a frame with no origin ([b3f65bf](https://github.com/TaliaMarine/dovecot-mailviewer/commit/b3f65bfafd00b11dcbc54dd2e6d85ad4e242e6fb))


### Bug Fixes

* **e2e:** the sign-in spec names the role exactly (the Help dialog holds the word too); docs: decisions FILESUI-1 to 5 ([d553fa8](https://github.com/TaliaMarine/dovecot-mailviewer/commit/d553fa81f73b2fae3cd6c985204fcf6c27fc5b91))
* **web:** name files and directories by what the row shows, not by an aria-label that could disagree with it, and lay the list out for a phone ([d2c73ea](https://github.com/TaliaMarine/dovecot-mailviewer/commit/d2c73ea2a7be0dbe5b000baa3c53d4a01cdde898))


### Performance Improvements

* **files:** find a directory's files in one pass, and leave out what is not read ([6228b17](https://github.com/TaliaMarine/dovecot-mailviewer/commit/6228b17708e509faaf73b0c2e266f690bc902071))

## [1.2.0](https://github.com/TaliaMarine/dovecot-mailviewer/compare/v1.1.3...v1.2.0) (2027-01-02)


### Features

* **chart:** the MCP port and its own Service; docs for the MCP endpoint and decisions MCP-1 to MCP-6 ([9c134eb](https://github.com/TaliaMarine/dovecot-mailviewer/commit/9c134eb9ba731e5468c66e1a86eacaec64ecdcca))
* **mcp:** the MCP endpoint: search, read, attachments, tags, cases and exports for an access token ([29406e2](https://github.com/TaliaMarine/dovecot-mailviewer/commit/29406e228fbe0da9c2413b7693431439ac38e64a))
* **search:** agent calls: restrictions and the closed Ignored view in the planner's one choke point; provenance on bulk changes; deeper tag names ([8aeafb6](https://github.com/TaliaMarine/dovecot-mailviewer/commit/8aeafb6fecf14b93ceab84141c917520bed63e82))
* **tokens:** personal access tokens for the MCP endpoint: secrets, scopes, restrictions, activity, and the /tokens API ([f137716](https://github.com/TaliaMarine/dovecot-mailviewer/commit/f1377167860f17203faf3d90e2084476a9e56782))
* **web:** a composable for access tokens, and the wording that describes them ([c98ed14](https://github.com/TaliaMarine/dovecot-mailviewer/commit/c98ed14c9f753ff44b7ca77ff428426f256ff91b))
* **web:** Settings → Connections: make, edit, rotate and revoke access tokens, with the secret shown once ([628c261](https://github.com/TaliaMarine/dovecot-mailviewer/commit/628c26103993faa8e9253b3fbd6c43f6fd47b37c))


### Bug Fixes

* **web:** a token's form fields are named by their labels alone, and a lifetime counts to the nearest day ([9bdc74c](https://github.com/TaliaMarine/dovecot-mailviewer/commit/9bdc74c916f5e33b13782c49fa056401f5f71185))

## [1.1.3](https://github.com/TaliaMarine/dovecot-mailviewer/compare/v1.1.2...v1.1.3) (2027-01-01)


### Bug Fixes

* **jobs:** a job still running at shutdown is cancelled and recorded, not left running ([cc5a5e1](https://github.com/TaliaMarine/dovecot-mailviewer/commit/cc5a5e1a166d28550071cabea18a5fd29dfdc78c))
* **text:** reading a message again keeps every decision OCR made, logos included ([21a9b25](https://github.com/TaliaMarine/dovecot-mailviewer/commit/21a9b25fa177e91dbcebcd68a4488a06d49f9fa8))

## [1.1.2](https://github.com/TaliaMarine/dovecot-mailviewer/compare/v1.1.1...v1.1.2) (2027-01-01)


### Bug Fixes

* **userdb:** a migration is not cut off by the deadline of whoever asked first ([1393980](https://github.com/TaliaMarine/dovecot-mailviewer/commit/13939808c17027a7b0c9055f3321143246db5471))

## [1.1.1](https://github.com/TaliaMarine/dovecot-mailviewer/compare/v1.1.0...v1.1.1) (2027-01-01)


### Bug Fixes

* **jobs:** every started River client carries the periodic schedule ([bc75bff](https://github.com/TaliaMarine/dovecot-mailviewer/commit/bc75bff076aed5e31dfffc84d9235224a58437f3))

## [1.1.0](https://github.com/TaliaMarine/dovecot-mailviewer/compare/v1.0.1...v1.1.0) (2027-01-01)


### Features

* **api:** /correspondents, /organisations, VIP marks, and the attachment shelf ([0576542](https://github.com/TaliaMarine/dovecot-mailviewer/commit/0576542bcf8e49d6099c42e851f2b4c430d9976a))
* **bundles:** booking confirmations count as receipts ([74c014f](https://github.com/TaliaMarine/dovecot-mailviewer/commit/74c014f93438ecb3158031ec0289bbe61e6ba339))
* **bundles:** GET /bundles, the bundle of a message, and corrections for a sender ([802e56b](https://github.com/TaliaMarine/dovecot-mailviewer/commit/802e56bc16e5e3ae7ea27030f4c91cc4431f8ab1))
* **bundles:** header signals and the scorer ([941fddb](https://github.com/TaliaMarine/dovecot-mailviewer/commit/941fddb6a0d17615f1dbe8dbfaaed3f1f5a5b65d))
* **bundles:** scoring job, bundle: search term, corrections and header backfill ([b061729](https://github.com/TaliaMarine/dovecot-mailviewer/commit/b061729efd930f0ef1464a2ddeaca2d0f3c899b9))
* **bundles:** the Bundles list in the sidebar, the bundle in the reader, and the correction ([05e6be5](https://github.com/TaliaMarine/dovecot-mailviewer/commit/05e6be52e107fda8c0d871de1eaef9f6d3e821eb))
* **correspondents:** people, organisations, person cards and VIPs from the messages ([47b77fa](https://github.com/TaliaMarine/dovecot-mailviewer/commit/47b77fa18ec81d5c2a9bdd7486fdbcc4b8fec17a))
* **export:** PDF bundle export with cover, contents, bookmarks and page numbers ([24ce144](https://github.com/TaliaMarine/dovecot-mailviewer/commit/24ce144ff23faf1aeabc5fbe4d1a233306d740ad))
* **export:** XLSX, Maildir zip and attachments zip formats ([ce833b5](https://github.com/TaliaMarine/dovecot-mailviewer/commit/ce833b580e96bcfb85b0ef3b089673aa9996245b))
* **organize:** cases with a timeline, rules with a backfill preview, and a command palette ([0f71e43](https://github.com/TaliaMarine/dovecot-mailviewer/commit/0f71e43df29697f74a9e1276c5e28b3db643e311))
* **search:** follow-up radar, is:vip, and the ext:, mime: and att: terms ([afbab8a](https://github.com/TaliaMarine/dovecot-mailviewer/commit/afbab8a7d053bd06286262b54c389d6f1e50e7b2))
* **shelf:** hash every attachment and read the existing ones again ([3dd7d82](https://github.com/TaliaMarine/dovecot-mailviewer/commit/3dd7d82c4318b0540c34dc68742b30fcd72d63c4))
* **shelf:** list attachments deduplicated by hash, with facets and their messages ([c73d8d6](https://github.com/TaliaMarine/dovecot-mailviewer/commit/c73d8d6ad4270515ac8726a8715898890fd59237))
* **web:** the People view and the Attachments shelf ([3be2cba](https://github.com/TaliaMarine/dovecot-mailviewer/commit/3be2cba94f721334cbb2756e3ed972aca3d2e193))


### Bug Fixes

* **cases:** the timeline query had its join after the where clause; e2e for cases, rules and the palette ([8ba6f03](https://github.com/TaliaMarine/dovecot-mailviewer/commit/8ba6f0320b1e42d16bc6e73cf90ee1f987526f55))
* **text:** reading a message again keeps what OCR already read ([e58b8fd](https://github.com/TaliaMarine/dovecot-mailviewer/commit/e58b8fd873d3c5776aac8803a4d22ee9d9f68afd))


### Performance Improvements

* **correspondents:** measured at 100,000 messages, with the indexes the radar and the lists need ([00e0f3d](https://github.com/TaliaMarine/dovecot-mailviewer/commit/00e0f3d1cb9f36f04e3763fb3111fa3175eaeeca))

## [1.0.1](https://github.com/TaliaMarine/dovecot-mailviewer/compare/v1.0.0...v1.0.1) (2026-12-29)


### Bug Fixes

* **deps:** bump the actions group with 2 updates ([#1](https://github.com/TaliaMarine/dovecot-mailviewer/issues/1)) ([911f375](https://github.com/TaliaMarine/dovecot-mailviewer/commit/911f375f93adade11b9568aa2f3b761a710608d4))

## 1.0.0 (2026-12-29)


### Features

* **postgres:** a dedicated role for pg-backup to read every database with ([6d373c7](https://github.com/TaliaMarine/dovecot-mailviewer/commit/6d373c703c73b1360c81ed72515e495cb59c21e8))
* small changes ([9953dd4](https://github.com/TaliaMarine/dovecot-mailviewer/commit/9953dd478b921f4c1596692b986a2bf76fdb5638))


### Bug Fixes

* **userdb:** a backup role could not actually connect to anything ([d4caa15](https://github.com/TaliaMarine/dovecot-mailviewer/commit/d4caa1559ff8ff494b95c7b1bd5ad35ba979f777))
* **webui:** don't treat exact-match reserved paths as prefixes ([#10](https://github.com/TaliaMarine/dovecot-mailviewer/issues/10)) ([ff73c2f](https://github.com/TaliaMarine/dovecot-mailviewer/commit/ff73c2f4ceaac65dd024caa730c1f4b54d27be5f))
