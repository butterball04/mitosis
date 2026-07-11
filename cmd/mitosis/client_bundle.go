package main

import (
	"fmt"
	"os"
	"strings"

	"github.com/butterball04/mitosis/internal/config"
	"github.com/spf13/cobra"
)

func adminClientCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "client",
		Short: "Generate safe developer onboarding artifacts",
		Example: strings.TrimSpace(`
  mitosis admin client bundle --api-url https://127.0.0.1:18400 --token-aws-ssm /mitosis/client/token --ca-cert /var/lib/mitosis/tls/ca.pem --transport ssm --instance-id i-123 --aws-region us-east-1 --output developer.bundle.yaml
`),
	}
	cmd.AddCommand(clientBundleCmd())
	return cmd
}

func clientBundleCmd() *cobra.Command {
	var apiURL, tokenEnv, tokenFile, tokenSSM, caCert, transport, output string
	var instanceID, awsRegion, awsProfile, sshUser, sshHost, identityFile string

	cmd := &cobra.Command{
		Use:   "bundle",
		Short: "Generate a portable client bundle without secret values",
		Example: strings.TrimSpace(`
  mitosis admin client bundle --api-url https://127.0.0.1:18400 --token-aws-ssm /mitosis/client/token --ca-cert /var/lib/mitosis/tls/ca.pem --transport ssm --instance-id i-123 --aws-region us-east-1 --output developer.bundle.yaml
`),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !strings.HasPrefix(apiURL, "https://") {
				return fmt.Errorf("--api-url must use https://")
			}
			tokenRef, err := sourceSecretRef(tokenEnv, tokenFile, tokenSSM)
			if err != nil {
				return fmt.Errorf("client token: %w", err)
			}
			if caCert == "" || output == "" {
				return fmt.Errorf("--ca-cert and --output are required")
			}
			caPEM, err := os.ReadFile(caCert)
			if err != nil {
				return fmt.Errorf("read CA certificate: %w", err)
			}
			tunnel := config.TunnelConfig{Transport: transport, LocalHost: "127.0.0.1", RemoteHost: "127.0.0.1"}
			switch transport {
			case "ssm":
				if instanceID == "" || awsRegion == "" {
					return fmt.Errorf("SSM transport requires --instance-id and --aws-region")
				}
				tunnel.Enabled = true
				tunnel.InstanceID = instanceID
				tunnel.AWSRegion = awsRegion
				tunnel.AWSProfile = awsProfile
			case "ssh":
				if sshUser == "" || sshHost == "" {
					return fmt.Errorf("SSH transport requires --ssh-user and --ssh-host")
				}
				tunnel.Enabled = true
				tunnel.SSHUser = sshUser
				tunnel.SSHHost = sshHost
				tunnel.IdentityFile = identityFile
			case "direct":
				tunnel.Transport = "ssh"
			default:
				return fmt.Errorf("--transport must be direct, ssh, or ssm")
			}
			bundle := &config.ClientBundle{
				Version:       1,
				APIURL:        apiURL,
				Token:         tokenRef,
				CACertificate: string(caPEM),
				Connect:       config.ConnectConfig{Tunnel: tunnel},
			}
			if err := config.WriteClientBundle(output, bundle); err != nil {
				return err
			}
			result := map[string]any{"bundle_file": output, "contains_secret_values": false, "transport": transport}
			if jsonOut {
				return emitJSON(cmd.OutOrStdout(), result)
			}
			if !quietOut {
				fmt.Fprintf(cmd.OutOrStdout(), "Client bundle written to %s\n", output)
				fmt.Fprintln(cmd.OutOrStdout(), "Contains secret values: false")
				fmt.Fprintf(cmd.OutOrStdout(), "Developer import: mitosis configure --bundle %s\n", output)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&apiURL, "api-url", "", "HTTPS API URL visible to the client")
	cmd.Flags().StringVar(&tokenEnv, "token-env", "", "client token environment variable")
	cmd.Flags().StringVar(&tokenFile, "token-file", "", "client token file path")
	cmd.Flags().StringVar(&tokenSSM, "token-aws-ssm", "", "client token AWS SSM SecureString parameter")
	cmd.Flags().StringVar(&caCert, "ca-cert", "", "API CA certificate to embed")
	cmd.Flags().StringVar(&transport, "transport", "direct", "client transport: direct, ssh, or ssm")
	cmd.Flags().StringVar(&instanceID, "instance-id", "", "SSM instance ID")
	cmd.Flags().StringVar(&awsRegion, "aws-region", "", "SSM AWS region")
	cmd.Flags().StringVar(&awsProfile, "aws-profile", "", "optional AWS profile")
	cmd.Flags().StringVar(&sshUser, "ssh-user", "", "SSH tunnel user")
	cmd.Flags().StringVar(&sshHost, "ssh-host", "", "SSH tunnel host")
	cmd.Flags().StringVar(&identityFile, "identity-file", "", "SSH identity file")
	cmd.Flags().StringVar(&output, "output", "", "bundle output path")
	return cmd
}

func configureCmd() *cobra.Command {
	var bundlePath string
	cmd := &cobra.Command{
		Use:   "configure",
		Short: "Install a client configuration bundle",
		Example: strings.TrimSpace(`
  mitosis configure --bundle developer.bundle.yaml
`),
		RunE: func(cmd *cobra.Command, args []string) error {
			if bundlePath == "" {
				return fmt.Errorf("--bundle is required")
			}
			path := config.ResolveClientConfigPath(cfgPath)
			clientCfg, err := config.InstallClientBundle(bundlePath, path)
			if err != nil {
				return err
			}
			result := map[string]any{"configured": true, "config_file": path, "api_url": clientCfg.API.URL, "ca_cert_file": clientCfg.API.CACertFile}
			if jsonOut {
				return emitJSON(cmd.OutOrStdout(), result)
			}
			if !quietOut {
				fmt.Fprintf(cmd.OutOrStdout(), "Client configured at %s\n", path)
				fmt.Fprintln(cmd.OutOrStdout(), "Next: mitosis status")
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&bundlePath, "bundle", "", "client bundle generated by an operator")
	return cmd
}
