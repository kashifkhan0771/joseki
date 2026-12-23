module github.com/kashifkhan0771/joseki/lua

go 1.27.0

require (
	github.com/kashifkhan0771/joseki v0.1.0
	github.com/yuin/gopher-lua v1.1.2
)

// The two modules live in one repository. This makes them work together here.
replace github.com/kashifkhan0771/joseki => ../
