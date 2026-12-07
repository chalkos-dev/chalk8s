// The frozen reference tree: a module of its own, so the root module's packages leave it out. It
// does not build; its files leave it one by one as the flavor is rebuilt, and the last port deletes
// it.
module github.com/chalkos-dev/chalk8s/frozen

go 1.27
