// Tauri externalBin looks for a host-triple suffix even during development.
import {execFileSync} from "node:child_process";
import {mkdirSync,readFileSync} from "node:fs";
import {fileURLToPath} from "node:url";
const cwd=fileURLToPath(new URL("../../../",import.meta.url));
const host=execFileSync("rustc",["-vV"],{encoding:"utf8"}).match(/^host: (.+)$/m)?.[1].trim();
if (!host) throw new Error("Cannot determine Rust target");
const target=process.env.TAURI_ENV_TARGET_TRIPLE || host;
const [arch,,os]=target.split("-");
const GOOS={darwin:"darwin",linux:"linux",windows:"windows"}[os];
const GOARCH={x86_64:"amd64",aarch64:"arm64",i686:"386"}[arch];
if (!GOOS || !GOARCH) throw new Error("Unsupported sidecar target "+target);
mkdirSync(cwd+"bin",{recursive:true});
const version=readFileSync(cwd+"VERSION","utf8").trim();
execFileSync("go",["build","-trimpath","-ldflags","-s -w -X main.AppVersion="+version,"-o",
  "bin/conduit-"+target+(GOOS==="windows"?".exe":""),"./cmd/conduit"],
  {cwd,stdio:"inherit",env:{...process.env,GOARCH,GOOS}});
