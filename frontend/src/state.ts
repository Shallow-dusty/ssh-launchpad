import { detectLanguage } from "./i18n";
import { defaultProfile } from "./profile";
import type { ViewState } from "./views";
import type { WireDesktopJoinPreview, WireFirewallPolicy, WireReport } from "../../build/contracts/wire-types";

export type View = "home" | "wizard" | "advanced" | "access";
export interface AppState extends ViewState {
  view: View;
  backend: boolean;
  toast: string;
  accessPreview?: WireDesktopJoinPreview;
  accessReport?: WireReport;
  accessSelected: string[];
  accessFirewall: WireFirewallPolicy;
  accessAcknowledged: boolean;
  accessLogout: boolean;
  accessError: string;
}

export function createState(backend: boolean): AppState {
  return {
    language: detectLanguage(),
    view: "home",
    mode: "setup",
    step: 0,
    profile: structuredClone(defaultProfile),
    personalCard: {
      displayName: "",
      controllerName: "",
      note: ""
    },
    busy: false,
    backend,
    detectedKeys: [],
    progress: [],
    planError: "",
    installState: "idle",
    installError: "",
    checkError: "",
    cardImportError: "",
    verifyError: "",
    toast: "",
    componentIDs: [],
    accessSelected: [],
    accessFirewall: defaultProfile.exposure.firewallPolicy ?? "strict",
    accessAcknowledged: false,
    accessLogout: true,
    accessError: "",
    showNetwork: false,
    showKey: false,
    keyAttempted: false
  };
}
