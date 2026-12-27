module rhodes-ios-proxy-on-windows

go 1.22

require (
	rhodes.local/iosproxy v0.0.0
	rhodes.local/postsrewrite v0.0.0
)

replace rhodes.local/iosproxy => ../shared/go/iosproxy
replace rhodes.local/postsrewrite => ../shared/go/postsrewrite
