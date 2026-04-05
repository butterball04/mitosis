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

output "security_group_id" {
  description = "Security group ID"
  value       = aws_security_group.mitosis.id
}

output "ssh_command" {
  description = "SSH command to connect"
  value       = "ssh -i ~/.ssh/${var.key_name}.pem ubuntu@${coalesce(aws_instance.mitosis.public_ip, aws_instance.mitosis.private_ip)}"
}

output "teardown_command" {
  description = "Command to destroy all resources"
  value       = "cd infra && terraform destroy -auto-approve"
}
