// sar is one binary: the API + UI server, the CLI, the MCP tool server and
// the ops commands. cmd/server is the same binary at the path Vercel's Go
// preset looks for.
package main

import "github.com/MAKaminski/sar-filer/sar-filer/internal/app"

func main() { app.Main() }
