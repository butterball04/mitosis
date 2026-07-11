locals {
  mitosis_host       = coalesce(aws_instance.mitosis.public_ip, aws_instance.mitosis.private_ip)
  install_script_ref = var.mitosis_version == "latest" ? "main" : var.mitosis_version
  install_script_url = "https://raw.githubusercontent.com/butterball04/mitosis/${local.install_script_ref}/scripts/install.sh"
}

output "instance_id" {
  description = "EC2 instance ID"
  value       = aws_instance.mitosis.id
}

output "private_ip" {
  description = "Private IP of the mitosis host"
  value       = aws_instance.mitosis.private_ip
}

output "public_ip" {
  description = "Public IP of the mitosis host (if assigned)"
  value       = aws_instance.mitosis.public_ip
}

output "host_address" {
  description = "Best host address for SSH, setup, and client API access"
  value       = local.mitosis_host
}

output "security_group_id" {
  description = "Security group ID"
  value       = aws_security_group.mitosis.id
}

output "ssh_command" {
  description = "Optional SSH break-glass command"
  value       = var.key_name == null ? null : "ssh -i ~/.ssh/${var.key_name}.pem ubuntu@${local.mitosis_host}"
}

output "ssm_session_command" {
  description = "Default operator session command"
  value       = "aws ssm start-session --region ${var.aws_region} --target ${aws_instance.mitosis.id}"
}

output "ssm_api_tunnel_command" {
  description = "Forward localhost:18400 to the private Mitosis API"
  value       = "aws ssm start-session --region ${var.aws_region} --target ${aws_instance.mitosis.id} --document-name AWS-StartPortForwardingSessionToRemoteHost --parameters host=127.0.0.1,portNumber=8400,localPortNumber=18400"
}

output "install_command" {
  description = "Command to install mitosis on the host after SSH"
  value       = "curl -fsSL ${local.install_script_url} | sudo env VERSION=${var.mitosis_version} sh"
}

output "setup_command" {
  description = "Guided setup command to run after installing mitosis"
  value       = "sudo mitosis admin connector add --advertise-address ${local.mitosis_host}"
}

output "api_url" {
  description = "Default API URL after setup if you accept the default port"
  value       = "https://${local.mitosis_host}:8400"
}

output "next_steps" {
  description = "Suggested post-apply commands to finish provisioning"
  value       = <<-EOT
1. Open a private operator session:
   aws ssm start-session --region ${var.aws_region} --target ${aws_instance.mitosis.id}

2. Mitosis is installed by cloud-init. Inspect setup if needed:
   sudo tail -n 200 /var/log/mitosis-setup.log

3. Run guided setup:
   sudo mitosis admin connector add --advertise-address ${local.mitosis_host}

4. Share the API URL with clients after setup:
   https://${local.mitosis_host}:8400
EOT
}

output "teardown_command" {
  description = "Command to destroy all resources"
  value       = "cd infra && terraform destroy -auto-approve"
}
