{
  config,
  lib,
  pkgs,
  options,
  ...
}:

# The local Matrix homeserver (Conduit): loopback only, federation off. Registers the HM-scoped
# launchd agent `matrix-conduit`, renders its config as a store file passed through CONDUIT_CONFIG
# (so a change restarts it), and installs `matrix-conduit-init`, the account script. Generic: the
# server name, the account list and the well-known client URL are the consumer's.
# The system-scope log source and alert rule live in darwin/modules/matrix-conduit.
let
  cfg = config.phillipgreenii.programs.matrix-conduit;
  isDarwin = pkgs.stdenv.hostPlatform.isDarwin;
  # The registry option's DECLARATION gates the attribute (see home/programs/hermes).
  hasLaunchdRegistry = options.phillipgreenii.programs ? launchdServices;

  tomlFormat = pkgs.formats.toml { };

  configDir = "${config.xdg.configHome}/matrix-conduit";
  dataDir = "${config.xdg.dataHome}/matrix-conduit";
  logDir = "${config.xdg.stateHome}/matrix-conduit-launchd";
  logFile = "${logDir}/conduit.log";
  tokenFile = "${configDir}/registration-token";
  emergencyFile = "${configDir}/emergency-password";
  homeserverUrl = "http://127.0.0.1:${toString cfg.port}";

  # Every setting the design requires. The store file cannot expand variables, so the database
  # path is an absolute path rendered at evaluation from xdg.dataHome.
  settings = {
    global = {
      address = "127.0.0.1";
      inherit (cfg) port;
      server_name = cfg.serverName;
      allow_federation = false;
      trusted_servers = [ ];
      allow_check_for_updates = false; # on by default; it phones conduit.rs
      allow_encryption = false;
      allow_registration = false; # opened only through the wrapper while the token file exists
      database_backend = "rocksdb";
      database_path = dataDir;
    }
    // lib.optionalAttrs (cfg.wellKnownClient != null) {
      well_known.client = cfg.wellKnownClient;
    };
  };
  configFile = tomlFormat.generate "matrix-conduit.toml" settings;

  initPath = lib.makeBinPath [
    pkgs.bash
    pkgs.coreutils
    pkgs.curl
    pkgs.jq
    pkgs.gnused
  ];
  initCommand = pkgs.writeShellScriptBin "matrix-conduit-init" ''
    export PATH=${initPath}:$PATH
    exec bash ${./matrix-conduit-init.sh} \
      --homeserver ${lib.escapeShellArg homeserverUrl} \
      --server-name ${lib.escapeShellArg cfg.serverName} \
      ${lib.concatMapStringsSep " " (u: "--user ${lib.escapeShellArg u}") cfg.users} \
      --config-dir ${lib.escapeShellArg configDir} \
      --label ${lib.escapeShellArg cfg.label} \
      "$@"
  '';
in
{
  options.phillipgreenii.programs.matrix-conduit = {
    enable = lib.mkEnableOption "the Conduit Matrix homeserver (loopback only, federation off) as an HM-scoped launchd agent";

    package = lib.mkPackageOption pkgs "matrix-conduit" { };

    serverName = lib.mkOption {
      type = lib.types.str;
      example = "matrix.example.localhost";
      description = ''
        The Matrix server name. Permanent: every user id and room id embeds it, so changing it
        means a new database. No default; the consumer sets it.
      '';
    };

    port = lib.mkOption {
      type = lib.types.port;
      default = 6167;
      description = "The loopback port Conduit listens on (127.0.0.1 only).";
    };

    users = lib.mkOption {
      type = lib.types.listOf lib.types.str;
      example = [
        "alice"
        "bot"
      ];
      description = ''
        The ordered account names (localparts). `matrix-conduit-init` registers them in this
        order, and Conduit makes the first one the server admin. The first account's password is
        printed once and never stored; every later account has a 0600 password file
        `<name>.password` in `configDir` (see `passwordFiles`). No default.
      '';
    };

    wellKnownClient = lib.mkOption {
      type = lib.types.nullOr lib.types.str;
      default = null;
      example = "https://matrix.example.localhost";
      description = ''
        Conduit's `well_known.client` URL: the base URL clients are told to use. Null renders
        nothing.
      '';
    };

    label = lib.mkOption {
      type = lib.types.str;
      default = "com.phillipg.matrix-conduit";
      description = "The launchd label of the Conduit agent (what a reverse proxy registration serves from).";
    };

    # Read-only values other modules default from.
    homeserverUrl = lib.mkOption {
      type = lib.types.str;
      readOnly = true;
      default = homeserverUrl;
      description = "The loopback client-server URL.";
    };
    accountIds = lib.mkOption {
      type = lib.types.listOf lib.types.str;
      readOnly = true;
      default = map (u: "@${u}:${cfg.serverName}") cfg.users;
      description = "The full Matrix ids of `users`, in order.";
    };
    configDir = lib.mkOption {
      type = lib.types.str;
      readOnly = true;
      default = configDir;
      description = "The 0700 directory holding the registration token, the emergency password and the password files.";
    };
    passwordFiles = lib.mkOption {
      type = lib.types.attrsOf lib.types.str;
      readOnly = true;
      default = lib.listToAttrs (
        map (u: lib.nameValuePair u "${configDir}/${u}.password") (lib.drop 1 cfg.users)
      );
      description = "Account name to password file, for every account after the first.";
    };
    initCommand = lib.mkOption {
      type = lib.types.str;
      readOnly = true;
      default = "${initCommand}/bin/matrix-conduit-init";
      description = "The `matrix-conduit-init` executable with this module's values baked in.";
    };
    logFile = lib.mkOption {
      type = lib.types.str;
      readOnly = true;
      default = logFile;
      description = "The file Conduit's output (stdout and stderr) is written to.";
    };
    settings = lib.mkOption {
      type = lib.types.attrs;
      readOnly = true;
      internal = true;
      default = settings;
      description = "The attribute set the config file is rendered from (for the eval tests).";
    };
    configFile = lib.mkOption {
      type = lib.types.path;
      readOnly = true;
      default = configFile;
      description = "The rendered Conduit config (a store file).";
    };
  };

  config = lib.mkMerge [
    (lib.mkIf cfg.enable {
      assertions = [
        {
          assertion = cfg.users != [ ];
          message = "phillipgreenii.programs.matrix-conduit.users must name at least one account (the first is the admin).";
        }
        {
          assertion = lib.length (lib.unique cfg.users) == lib.length cfg.users;
          message = "phillipgreenii.programs.matrix-conduit.users must not repeat a name.";
        }
        {
          assertion = lib.all (u: builtins.match "[a-z0-9._-]+" u != null) cfg.users;
          message = "phillipgreenii.programs.matrix-conduit.users entries must be lowercase localparts (a-z, 0-9, '.', '_', '-').";
        }
        {
          assertion = cfg.serverName != "";
          message = "phillipgreenii.programs.matrix-conduit.serverName must be set.";
        }
        {
          assertion = !isDarwin || hasLaunchdRegistry;
          message = "phillipgreenii.programs.matrix-conduit.enable on darwin needs phillipgreenii.programs.launchdServices, which phillipgreenii-nix-personal's home module declares; import it alongside this module.";
        }
      ];

      home.packages = [ initCommand ];
    })

    (lib.optionalAttrs hasLaunchdRegistry {
      phillipgreenii.programs.launchdServices.userAgents.matrix-conduit =
        lib.mkIf (cfg.enable && isDarwin)
          {
            inherit (cfg) label;
            script = ''
              exec ${pkgs.bash}/bin/bash ${./conduit-start.sh}
            '';
            runAtLoad = true;
            keepAlive = true;
            # Conduit writes its tracing output to stdout; both streams go to ONE file, which is the
            # exact path the darwin companion registers as the raw log source.
            manageLogs.files = [ logFile ];
            serviceConfig = {
              StandardOutPath = logFile;
              StandardErrorPath = logFile;
              EnvironmentVariables = {
                CONDUIT_CONFIG = toString configFile;
                MATRIX_CONDUIT_BIN = "${cfg.package}/bin/conduit";
                MATRIX_CONDUIT_DATA_DIR = dataDir;
                MATRIX_CONDUIT_REGISTRATION_TOKEN_FILE = tokenFile;
                MATRIX_CONDUIT_EMERGENCY_PASSWORD_FILE = emergencyFile;
              };
            };
          };
    })
  ];
}
