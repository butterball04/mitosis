variable "aws_region" {
  description = "AWS region"
  type        = string
  default     = "ap-northeast-1"
}

variable "vpc_id" {
  description = "Staging VPC ID"
  type        = string
}

variable "subnet_id" {
  description = "Subnet to launch the instance in"
  type        = string
}

variable "ami_id" {
  description = "Ubuntu 22.04 ARM64 AMI ID"
  type        = string
}

variable "instance_type" {
  description = "EC2 instance type"
  type        = string
  default     = "t4g.medium"
}

variable "key_name" {
  description = "SSH key pair name"
  type        = string
}

variable "allowed_cidrs" {
  description = "CIDRs allowed to access SSH, API, and branch ports"
  type        = list(string)
}

variable "associate_public_ip" {
  description = "Associate a public IP address"
  type        = bool
  default     = false
}

variable "ebs_zfs_size_gb" {
  description = "Size of EBS volume for ZFS pool in GB"
  type        = number
  default     = 20
}

variable "ssh_cidrs" {
  description = "CIDRs allowed SSH access (temporary, for deployment)"
  type        = list(string)
  default     = []
}

variable "ebs_device" {
  description = "Device name for EBS volume attachment"
  type        = string
  default     = "/dev/xvdf"
}

variable "mitosis_version" {
  description = "Version tag to install on the host after SSH (default: latest)"
  type        = string
  default     = "latest"
}
