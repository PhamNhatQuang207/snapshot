# A stand-in for the admin EC2 box: Amazon Linux 2023 booted with systemd, so sshd, sudo and
# timers behave as on the real instance. Used by scripts/test-ansible.sh only.
FROM amazonlinux:2023
RUN dnf -y install systemd openssh-server openssh-clients sudo shadow-utils procps-ng python3 \
    && dnf clean all \
    && systemctl enable sshd \
    && useradd -m ec2-user \
    && install -d -m 700 -o ec2-user -g ec2-user /home/ec2-user/.ssh \
    && echo 'ec2-user ALL=(ALL) NOPASSWD:ALL' > /etc/sudoers.d/90-cloud-init-users \
    && chmod 0400 /etc/shadow
# Test-only: newer Ubuntu hosts confine /usr/sbin/unix_chkpwd with an AppArmor profile that also
# matches the container's copy and denies it the capability to read a mode-0000 /etc/shadow, which
# breaks PAM (sudo, SSH). Owner-readable shadow needs no capability. The real EC2 keeps 0000.
STOPSIGNAL SIGRTMIN+3
CMD ["/sbin/init"]
