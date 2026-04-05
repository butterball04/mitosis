terraform {
  required_version = ">= 1.0"

  required_providers {
    aws = {
      source  = "hashicorp/aws"
      version = "~> 5.0"
    }
  }
}

provider "aws" {
  region = var.aws_region
}

# --- Data sources ---

data "aws_vpc" "staging" {
  id = var.vpc_id
}

data "aws_subnet" "mitosis" {
  id = var.subnet_id
}

# --- Security Group ---

resource "aws_security_group" "mitosis" {
  name        = "mitosis-branch-host"
  description = "Security group for mitosis branch host"
  vpc_id      = var.vpc_id

  # SSH (temporary, for deployment/testing)
  ingress {
    description = "SSH"
    from_port   = 22
    to_port     = 22
    protocol    = "tcp"
    cidr_blocks = var.ssh_cidrs
  }

  # Mitosis REST API
  ingress {
    description = "Mitosis API"
    from_port   = 8400
    to_port     = 8400
    protocol    = "tcp"
    cidr_blocks = var.allowed_cidrs
  }

  # Branch MySQL ports
  ingress {
    description = "Branch MySQL ports"
    from_port   = 4001
    to_port     = 4010
    protocol    = "tcp"
    cidr_blocks = var.allowed_cidrs
  }

  # Base replica MySQL (for RDS replication)
  ingress {
    description = "Base replica MySQL"
    from_port   = 3307
    to_port     = 3307
    protocol    = "tcp"
    cidr_blocks = [data.aws_vpc.staging.cidr_block]
  }

  egress {
    from_port   = 0
    to_port     = 0
    protocol    = "-1"
    cidr_blocks = ["0.0.0.0/0"]
  }

  tags = {
    Name    = "mitosis-branch-host"
    Project = "mitosis"
  }
}

# --- EC2 Instance ---

resource "aws_instance" "mitosis" {
  ami                    = var.ami_id
  instance_type          = var.instance_type
  key_name               = var.key_name
  subnet_id              = var.subnet_id
  vpc_security_group_ids = [aws_security_group.mitosis.id]

  associate_public_ip_address = var.associate_public_ip

  root_block_device {
    volume_size = 20
    volume_type = "gp3"
    encrypted   = true
  }

  user_data = templatefile("${path.module}/user-data.sh", {
    ebs_device = var.ebs_device
  })

  tags = {
    Name    = "mitosis-branch-host"
    Project = "mitosis"
  }
}

# --- EBS Volume for ZFS ---

resource "aws_ebs_volume" "zfs" {
  availability_zone = data.aws_subnet.mitosis.availability_zone
  size              = var.ebs_zfs_size_gb
  type              = "gp3"
  encrypted         = true

  tags = {
    Name    = "mitosis-zfs-pool"
    Project = "mitosis"
  }
}

resource "aws_volume_attachment" "zfs" {
  device_name = var.ebs_device
  volume_id   = aws_ebs_volume.zfs.id
  instance_id = aws_instance.mitosis.id
}
