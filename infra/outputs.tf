locals {
  mitosis_host       = coalesce(aws_instance.mitosis.public_ip, aws_instance.mitosis.private_ip)
  install_script_ref = var.mitosis_version == "latest" ? "main" : var.mitosis_version
  install_script_url = "https://api.github.com/repos/butterball04/mitosis/contents/scripts/install.sh?ref=${local.install_script_ref}"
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
  description = "SSH command to connect"
  value       = "ssh -i ~/.ssh/${var.key_name}.pem ubuntu@${local.mitosis_host}"
}

output "install_command" {
  description = "Command to install mitosis on the host after SSH"
  value       = "curl -fsSL -H \"Authorization: token <token>\" -H \"Accept: application/vnd.github.raw\" ${local.install_script_url} | sudo env GITHUB_TOKEN=<token> VERSION=${var.mitosis_version} sh"
}

output "setup_command" {
  description = "Guided setup command to run after installing mitosis"
  value       = "sudo mitosis setup --advertise-address ${local.mitosis_host}"
}

output "api_url" {
  description = "Default API URL after setup if you accept the default port"
  value       = "https://${local.mitosis_host}:8400"
}

output "next_steps" {
  description = "Suggested post-apply commands to finish provisioning"
  value       = <<-EOT
1. SSH into the host:
   ssh -i ~/.ssh/${var.key_name}.pem ubuntu@${local.mitosis_host}

2. Install mitosis:
   curl -fsSL -H "Authorization: token <token>" -H "Accept: application/vnd.github.raw" ${local.install_script_url} | sudo env GITHUB_TOKEN=<token> VERSION=${var.mitosis_version} sh

3. Run guided setup:
   sudo mitosis setup --advertise-address ${local.mitosis_host}

4. Share the API URL with clients after setup:
   https://${local.mitosis_host}:8400
EOT
}

output "teardown_command" {
  description = "Command to destroy all resources"
  value       = "cd infra && terraform destroy -auto-approve"
}
